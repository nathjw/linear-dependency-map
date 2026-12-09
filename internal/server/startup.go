package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"
)

type BrowserOpener func(context.Context, string) error

type RunOptions struct {
	Port        int
	NoOpen      bool
	OpenBrowser BrowserOpener
	Output      io.Writer
}

// Run binds exactly the requested IPv4 loopback port, prints the actual URL,
// opens it best-effort, and drains the server on cancellation.
func Run(ctx context.Context, handler http.Handler, options RunOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if handler == nil || options.Output == nil {
		return errors.New("server handler and output are required")
	}
	listener, err := Listen(options.Port)
	if err != nil {
		return fmt.Errorf("cannot listen on 127.0.0.1:%d; check the port is valid and unused, or choose --port", options.Port)
	}
	defer listener.Close()
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		// A map can spend up to two minutes verifying identity, then another
		// two minutes loading/analyzing. Let that bounded work return its result.
		WriteTimeout: 5 * time.Minute, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	url := "http://" + listener.Addr().String()
	if _, err := fmt.Fprintln(options.Output, url); err != nil {
		return errors.New("cannot print local application URL")
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	if !options.NoOpen {
		opener := options.OpenBrowser
		if opener == nil {
			opener = OpenBrowser
		}
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := opener(openCtx, url)
		cancel()
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(options.Output, "Could not open a browser; open the printed URL manually.")
		}
	}
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("local HTTP server stopped unexpectedly")
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			<-done
			return errors.New("local HTTP server could not finish all requests before shutdown")
		}
		<-done
		return nil
	}
}

func OpenBrowser(ctx context.Context, url string) error {
	var command string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		command, args = "open", []string{url}
	case "windows":
		command, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		command, args = "xdg-open", []string{url}
	}
	return exec.CommandContext(ctx, command, args...).Run()
}
