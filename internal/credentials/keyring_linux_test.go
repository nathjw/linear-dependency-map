//go:build linux

package credentials

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const fakePromptPath dbus.ObjectPath = "/org/freedesktop/secrets/prompt/test"

type unansweredKeyring struct{ entered chan struct{} }

func (*unansweredKeyring) OpenSession(string, dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	return dbus.MakeVariant(""), "/org/freedesktop/secrets/session/test", nil
}
func (*unansweredKeyring) Unlock([]dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{}, fakePromptPath, nil
}
func (f *unansweredKeyring) Prompt(string) *dbus.Error { f.entered <- struct{}{}; return nil }
func (*unansweredKeyring) Close() *dbus.Error          { return nil }

func TestOSKeyringCancelsUnansweredPrompt(t *testing.T) {
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon needed for isolated native-provider regression")
	}
	daemon := exec.Command(path, "--session", "--nofork", "--print-address=1")
	stdout, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatal("no private D-Bus address")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", scanner.Text())
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	provider := &unansweredKeyring{entered: make(chan struct{}, 1)}
	for _, export := range []struct {
		path  dbus.ObjectPath
		iface string
	}{{"/org/freedesktop/secrets", "org.freedesktop.Secret.Service"}, {fakePromptPath, "org.freedesktop.Secret.Prompt"}, {"/org/freedesktop/secrets/session/test", "org.freedesktop.Secret.Session"}} {
		if err := conn.Export(provider, export.path, export.iface); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.RequestName("org.freedesktop.secrets", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	ring := OSKeyring{}
	for _, operation := range []string{"get", "set", "delete"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				switch operation {
				case "get":
					_, err := ring.Get(ctx, "ldm-test", "test")
					done <- err
				case "set":
					done <- ring.Set(ctx, "ldm-test", "test", make([]byte, 32))
				case "delete":
					done <- ring.Delete(ctx, "ldm-test", "test")
				}
			}()
			select {
			case <-provider.entered:
			case err := <-done:
				t.Fatalf("provider did not reach prompt: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("provider did not reach prompt")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation after prompt began: %v", err)
				}
			case <-time.After(time.Second):
				// Unblock the old implementation so the regression failure leaves no
				// provider goroutine running. The fixed implementation never needs this.
				_ = conn.Emit(fakePromptPath, "org.freedesktop.Secret.Prompt.Completed", true, dbus.MakeVariant([]dbus.ObjectPath{}))
				select {
				case <-done:
				case <-time.After(time.Second):
				}
				t.Fatal("in-flight OS keyring call ignored cancellation")
			}
		})
	}
}
