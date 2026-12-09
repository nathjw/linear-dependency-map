package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/server"
	"github.com/nathjw/linear-dependency-map/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println("Usage: ldm serve --fixture <name> [--port 8787] [--no-open]\nF0 serves embedded demonstration data; live serve and auth set/clear arrive in A1/A2.\nFixtures: " + strings.Join(fixtures.Names(), ", "))
		return nil
	}
	if args[0] == "auth" {
		return errors.New("credential commands are not implemented in F0; use serve --fixture reference")
	}
	if args[0] != "serve" {
		return errors.New("unknown command; run ldm help")
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	name := flags.String("fixture", "", "embedded demonstration fixture (required in F0)")
	port := flags.Int("port", 8787, "IPv4 loopback port (0 chooses an available port)")
	flags.Bool("no-open", false, "reserved for A1; F0 always prints the URL without opening a browser")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments; run ldm help")
	}
	if *name == "" {
		return errors.New("live Linear loading is not implemented in F0; use ldm serve --fixture reference")
	}
	f, err := fixtures.Read(*name)
	if err != nil {
		return err
	}
	service, err := fixtures.NewService(*name)
	if err != nil {
		return err
	}
	prefs, err := server.NewMemoryPreferences(contract.Preferences{ContractVersion: contract.Version, Selection: &f.Cases[0].Input.Selection, Review: f.Cases[0].Input.Review})
	if err != nil {
		return err
	}
	type demoCase struct {
		Name      string                            `json:"name"`
		Selection contract.Selection                `json:"selection"`
		Positions map[contract.ID]fixtures.Position `json:"positions"`
	}
	cases := []demoCase{}
	for _, c := range f.Cases {
		cases = append(cases, demoCase{c.Name, c.Input.Selection, c.Positions})
	}
	demo := struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Cases       []demoCase `json:"cases"`
	}{f.Name, f.Description, cases}
	handler, err := server.New(server.Options{Selectors: service, Maps: service, Preferences: prefs, Assets: web.Assets(), Demo: demo})
	if err != nil {
		return err
	}
	listener, err := server.Listen(*port)
	if err != nil {
		return fmt.Errorf("cannot listen on IPv4 loopback: %w", err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	fmt.Printf("Demonstration data only (%s); no live Linear connection.\nhttp://%s\n", *name, listener.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			return err
		}
		return nil
	}
}
