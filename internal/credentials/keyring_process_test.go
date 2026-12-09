package credentials

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if RunKeyringHelper(os.Args[1:], os.Stdin, os.Stdout) {
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--test-keyring-helper" {
		mode := os.Args[2]
		runKeyringHelper(os.Stdin, os.Stdout, func(request keyringRequest) keyringResponse {
			if mode == "blocked" {
				// Account is a temporary control directory, never a real keyring account.
				_ = os.WriteFile(filepath.Join(request.Account, "entered"), []byte(request.Operation), 0600)
				for {
					if _, err := os.Stat(filepath.Join(request.Account, "release")); err == nil {
						break
					}
					time.Sleep(time.Millisecond)
				}
				_ = os.WriteFile(filepath.Join(request.Account, "late-mutation"), []byte("unexpected"), 0600)
			}
			if mode == "missing" || mode == "locked" || mode == "corrupt" || mode == "unavailable" {
				return keyringResponse{Error: mode}
			}
			if mode == "malformed" {
				_, _ = os.Stdout.WriteString("private-provider-diagnostic")
				return keyringResponse{}
			}
			if mode == "check-set" && request.Operation == "set" && !bytes.Equal(request.Key, bytes.Repeat([]byte{42}, 32)) {
				return keyringResponse{Error: "corrupt"}
			}
			if request.Operation == "get" {
				return keyringResponse{Key: bytes.Repeat([]byte{42}, 32)}
			}
			return keyringResponse{}
		})
		return
	}
	os.Exit(m.Run())
}

func fakeOSKeyring(mode string, command **exec.Cmd) OSKeyring {
	return OSKeyring{command: func(ctx context.Context) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "--test-keyring-helper", mode)
		if command != nil {
			*command = cmd
		}
		return cmd, nil
	}}
}
func waitForProvider(t *testing.T, path string, done <-chan error) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("provider returned before entering: %v", err)
		case <-deadline.C:
			t.Fatal("provider did not enter")
		case <-tick.C:
		}
	}
}

func TestKeyringInFlightCancellationWaitsForProviderExit(t *testing.T) {
	for _, operation := range []string{"get", "set", "delete"} {
		t.Run(operation, func(t *testing.T) {
			directory := t.TempDir()
			var command *exec.Cmd
			ring := fakeOSKeyring("blocked", &command)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				switch operation {
				case "get":
					_, err := ring.Get(ctx, "test", directory)
					done <- err
				case "set":
					done <- ring.Set(ctx, "test", directory, bytes.Repeat([]byte{42}, 32))
				case "delete":
					done <- ring.Delete(ctx, "test", directory)
				}
			}()
			waitForProvider(t, filepath.Join(directory, "entered"), done)
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("in-flight provider ignored cancellation")
			}
			if command.ProcessState == nil {
				t.Fatal("returned before waiting for provider exit")
			}
			if err := command.Process.Kill(); !errors.Is(err, os.ErrProcessDone) {
				t.Fatalf("provider still running: %v", err)
			}
			_ = os.WriteFile(filepath.Join(directory, "release"), nil, 0600)
			if _, err := os.Stat(filepath.Join(directory, "late-mutation")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("cancelled provider resumed a mutation")
			}
		})
	}
}

func TestStoreLockHeldUntilCancelledProviderExits(t *testing.T) {
	for _, operation := range []string{"load", "set", "clear"} {
		t.Run(operation, func(t *testing.T) {
			s, ring := testStore(t)
			if operation != "set" {
				mustSet(t, s, "saved-secret")
			}
			control := t.TempDir()
			s.account = control
			var command *exec.Cmd
			blocked := fakeOSKeyring("blocked", &command)
			// Set must reach the mutating provider call, not stop at its initial Get.
			s.keyring = &keyringForOperation{OSKeyring: blocked, base: ring, blockGet: operation == "load"}
			other, _ := NewFileStore(s.dir, ring)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				switch operation {
				case "load":
					_, err := s.Load(ctx)
					done <- err
				case "set":
					done <- s.Set(ctx, []byte("new-secret"))
				case "clear":
					done <- s.Clear(ctx)
				}
			}()
			waitForProvider(t, filepath.Join(control, "entered"), done)
			if err := other.Set(context.Background(), []byte("concurrent-secret")); !errors.Is(err, ErrBusy) {
				t.Fatal("store released lock while provider active")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("store cancellation stuck")
			}
			if command.ProcessState == nil {
				t.Fatal("store released lock before provider wait")
			}
			if operation == "load" {
				wantLoad(t, other, "saved-secret")
			}
			mustSet(t, other, "after-cancel")
			wantLoad(t, other, "after-cancel")
			_ = os.WriteFile(filepath.Join(control, "release"), nil, 0600)
			if _, err := os.Stat(filepath.Join(control, "late-mutation")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("cancelled mutation outlived store lock")
			}
		})
	}
}

type keyringForOperation struct {
	OSKeyring
	base     *fakeKeyring
	blockGet bool
}

func (k *keyringForOperation) Get(ctx context.Context, service, account string) ([]byte, error) {
	if k.blockGet {
		return k.OSKeyring.Get(ctx, service, account)
	}
	return k.base.Get(ctx, service, account)
}

func TestKeyringHelperProtocolAndRedaction(t *testing.T) {
	ring := fakeOSKeyring("success", nil)
	key, err := ring.Get(context.Background(), "test", "account")
	if err != nil || !bytes.Equal(key, bytes.Repeat([]byte{42}, 32)) {
		t.Fatalf("get protocol failed: %v", err)
	}
	ring = fakeOSKeyring("check-set", nil)
	if err := ring.Set(context.Background(), "test", "account", key); err != nil {
		t.Fatal(err)
	}
	if err := ring.Delete(context.Background(), "test", "account"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code string
		want error
	}{{"missing", ErrKeyMissing}, {"locked", ErrKeyLocked}, {"corrupt", ErrCorrupt}, {"unavailable", ErrKeyUnavailable}, {"malformed", ErrKeyUnavailable}} {
		ring := fakeOSKeyring(tc.code, nil)
		_, err := ring.Get(context.Background(), "test", "account")
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: %v", tc.code, err)
		}
		if strings.Contains(err.Error(), "private-provider-diagnostic") {
			t.Fatal("raw provider output exposed")
		}
	}
	var output bytes.Buffer
	if !RunKeyringHelper([]string{keyringHelperArgument}, strings.NewReader("invalid-private-request"), &output) {
		t.Fatal("helper not recognized")
	}
	var response keyringResponse
	if json.Unmarshal(output.Bytes(), &response) != nil || response.Error != "unavailable" {
		t.Fatal("invalid helper request not rejected")
	}
	if strings.Contains(output.String(), "private-request") {
		t.Fatal("request exposed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ring.Get(ctx, "test", "account"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
