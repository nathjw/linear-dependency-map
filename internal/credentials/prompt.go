package credentials

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// ReadHidden refuses pipes and arguments. Enter raw mode before starting the
// reader so cancellation cannot race a later terminal-mode change. The reader
// never changes terminal state; this function always restores it before return.
func ReadHidden(ctx context.Context, in *os.File, out io.Writer) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := int(in.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("API key setup requires an interactive terminal; run ldm auth set in your terminal")
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, errors.New("cannot read terminal settings")
	}
	defer term.Restore(fd, state)
	fmt.Fprint(out, "Linear API key (hidden): ")
	defer fmt.Fprint(out, "\r\n")
	type result struct {
		key []byte
		err error
	}
	done := make(chan result)
	go func() {
		key, err := readKey(in)
		select {
		case done <- result{key, err}:
		case <-ctx.Done():
			clear(key)
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		return r.key, r.err
	}
}

func readKey(in io.Reader) ([]byte, error) {
	key := make([]byte, 0, 128)
	var one [1]byte
	for {
		if _, err := io.ReadFull(in, one[:]); err != nil {
			clear(key)
			return nil, errors.New("cannot read API key from terminal")
		}
		switch one[0] {
		case '\r', '\n':
			return key, nil
		case 3, 4:
			clear(key)
			return nil, context.Canceled // Ctrl-C / Ctrl-D
		case 8, 127:
			if len(key) > 0 {
				key[len(key)-1] = 0
				key = key[:len(key)-1]
			}
		default:
			if len(key) == 4096 {
				clear(key)
				return nil, errors.New("API key is too long")
			}
			key = append(key, one[0])
		}
	}
}
