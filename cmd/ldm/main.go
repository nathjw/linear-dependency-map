package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/graph"
	"github.com/nathjw/linear-dependency-map/internal/linear"
	"github.com/nathjw/linear-dependency-map/internal/server"
	"github.com/nathjw/linear-dependency-map/web"
)

type identityValidator interface {
	Validate(context.Context, []byte) (contract.Identity, error)
}
type application struct {
	store         func() (credentials.Store, error)
	preferences   func() (contract.PreferenceStore, error)
	linearOptions linear.ClientOptions // Go-only test injection; never CLI/environment input.
	prompt        func(context.Context) ([]byte, error)
	identity      identityValidator
	open          server.BrowserOpener
	out           io.Writer
}

func main() {
	if credentials.RunKeyringHelper(os.Args[1:], os.Stdin, os.Stdout) {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	app := application{
		store: func() (credentials.Store, error) {
			dir, err := applicationDirectory()
			if err != nil {
				return nil, err
			}
			return credentials.NewFileStore(dir, credentials.OSKeyring{})
		},
		preferences: func() (contract.PreferenceStore, error) {
			dir, err := applicationDirectory()
			if err != nil {
				return nil, err
			}
			return server.NewFilePreferences(dir)
		},
		prompt:   func(ctx context.Context) ([]byte, error) { return credentials.ReadHidden(ctx, os.Stdin, os.Stderr) },
		identity: linear.NewIdentityClient(), open: server.OpenBrowser, out: os.Stdout,
	}
	return app.run(ctx, args)
}

func applicationDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot find your home directory")
	}
	return filepath.Join(home, ".ldm"), nil
}
func (a application) serve(ctx context.Context, name string, port int, noOpen bool) error {
	var handler http.Handler
	var err error
	if name != "" {
		handler, err = fixtureHandler(name)
		if err == nil {
			fmt.Fprintln(a.out, "Demonstration data only; no live Linear connection.")
		}
	} else {
		store, e := a.store()
		if e != nil {
			return e
		}
		key, e := store.Load(ctx)
		if e != nil {
			return e
		}
		defer clear(key)
		client, e := linear.NewClient(key, a.linearOptions)
		if e != nil {
			return e
		}
		if _, err := client.Identity(ctx); err != nil {
			return err
		}
		prefs, e := a.preferences()
		if e != nil {
			return e
		}
		maps, e := server.NewMapService(client, graph.Builder{}, graph.Analyzer{}, prefs)
		if e != nil {
			return e
		}
		handler, err = server.New(server.Options{Selectors: client, Maps: maps, Preferences: prefs, Assets: web.Assets()})
		if err == nil {
			fmt.Fprintln(a.out, "Connected to Linear with read-only access. Choose a team, project and milestones in the browser.")
		}
	}
	if err != nil {
		return err
	}
	return server.Run(ctx, handler, server.RunOptions{Port: port, NoOpen: noOpen, OpenBrowser: a.open, Output: a.out})
}

func (a application) auth(ctx context.Context, clearCredential bool) error {
	store, err := a.store()
	if err != nil {
		return err
	}
	if clearCredential {
		if err := store.Clear(ctx); err != nil {
			return err
		}
		fmt.Fprintln(a.out, "Local credential cleared. The key has not been revoked in Linear. Restart any running ldm server for this change to take effect.")
		return nil
	}
	key, err := a.prompt(ctx)
	if err != nil {
		return err
	}
	defer clear(key)
	key = bytes.TrimSpace(key)
	if _, err := a.identity.Validate(ctx, key); err != nil {
		return err
	}
	if err := store.Set(ctx, key); err != nil {
		return err
	}
	fmt.Fprintln(a.out, "Linear credential saved encrypted. Run ldm serve; restart any running ldm server to use the new credential.")
	return nil
}

func fixtureHandler(name string) (http.Handler, error) {
	f, err := fixtures.Read(name)
	if err != nil {
		return nil, errors.New("cannot load demonstration fixture; run ldm serve --help")
	}
	service, err := fixtures.NewService(name)
	if err != nil {
		return nil, err
	}
	prefs, err := server.NewMemoryPreferences(contract.Preferences{ContractVersion: contract.Version, Selection: &f.Cases[0].Input.Selection, Review: f.Cases[0].Input.Review})
	if err != nil {
		return nil, err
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
	return server.New(server.Options{Selectors: service, Maps: service, Preferences: prefs, Assets: web.Assets(), Demo: demo})
}
