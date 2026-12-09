//go:build linux

package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type promptOutput struct {
	ready  chan struct{}
	buffer bytes.Buffer
}

func (p *promptOutput) Write(b []byte) (int, error) {
	n, err := p.buffer.Write(b)
	if bytes.Contains(b, []byte("hidden")) {
		close(p.ready)
	}
	return n, err
}

func TestHiddenTerminalInputAndRestore(t *testing.T) {
	for _, mode := range []string{"enter", "ctrl-c", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			master := os.NewFile(uintptr(fd), "pty")
			defer master.Close()
			if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
				t.Fatal(err)
			}
			number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
			if err != nil {
				t.Fatal(err)
			}
			slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer slave.Close()
			before, err := term.GetState(int(slave.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			output := &promptOutput{ready: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				key []byte
				err error
			}
			done := make(chan result, 1)
			go func() { key, err := ReadHidden(ctx, slave, output); done <- result{key, err} }()
			select {
			case <-output.ready:
			case <-time.After(time.Second):
				t.Fatal("no hidden prompt")
			}
			state, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
			if err != nil {
				t.Fatal(err)
			}
			if state.Lflag&unix.ECHO != 0 {
				t.Fatal("terminal echo still enabled")
			}
			switch mode {
			case "enter":
				_, err = master.Write([]byte("test-secrex\x7ft\r"))
			case "ctrl-c":
				_, err = master.Write([]byte("test-secret\x03"))
			case "cancel":
				cancel()
			}
			if err != nil {
				t.Fatal(err)
			}
			var got result
			select {
			case got = <-done:
			case <-time.After(time.Second):
				t.Fatal("prompt did not finish")
			}
			if mode == "enter" {
				if got.err != nil || string(got.key) != "test-secret" {
					t.Fatal("hidden input mismatch")
				}
			} else if !errors.Is(got.err, context.Canceled) {
				t.Fatal(got.err)
			}
			after, err := term.GetState(int(slave.Fd()))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("terminal state not restored")
			}
			if strings.Contains(output.buffer.String(), "test-secret") {
				t.Fatal("secret in prompt output")
			}
			// The kernel must not have echoed any typed credential bytes to the master.
			poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			if n, err := unix.Poll(poll, 0); err != nil || n != 0 {
				t.Fatal("hidden input echoed to terminal")
			}
		})
	}
}
