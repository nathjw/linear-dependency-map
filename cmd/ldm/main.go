package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/linear"
	"github.com/nathjw/linear-dependency-map/internal/server"
	"github.com/nathjw/linear-dependency-map/web"
)

type identityValidator interface {
	Validate(context.Context, []byte) (contract.Identity, error)
}
type application struct {
	store    func() (credentials.Store, error)
	prompt   func(context.Context) ([]byte, error)
	identity identityValidator
	open     server.BrowserOpener
	out      io.Writer
}

func main() {
	if credentials.RunKeyringHelper(os.Args[1:], os.Stdin, os.Stdout) {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	app := application{
		store: func() (credentials.Store, error) {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, errors.New("cannot find your home directory")
			}
			return credentials.NewFileStore(filepath.Join(home, ".ldm"), credentials.OSKeyring{})
		},
		prompt:   func(ctx context.Context) ([]byte, error) { return credentials.ReadHidden(ctx, os.Stdin, os.Stderr) },
		identity: linear.NewIdentityClient(), open: server.OpenBrowser, out: os.Stdout,
	}
	return app.run(ctx, args)
}
func (a application) run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprintln(a.out, "Usage: ldm auth set | ldm auth clear | ldm serve [--port 8787] [--no-open] [--fixture <name>]\nCredential changes take effect after restart. Clear removes local credentials only; it does not revoke the key in Linear.\nFixtures: "+strings.Join(fixtures.Names(), ", "))
		return nil
	}
	if args[0] == "auth" {
		return a.auth(ctx, args[1:])
	}
	if args[0] != "serve" {
		return errors.New("unknown command; run ldm help")
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Do not echo untrusted arguments in errors.
	name := flags.String("fixture", "", "embedded demonstration fixture")
	port := flags.Int("port", 8787, "IPv4 loopback port (0 chooses an available port)")
	noOpen := flags.Bool("no-open", false, "print URL without opening a browser")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return a.run(ctx, []string{"help"})
		}
		return errors.New("invalid serve options; run ldm help")
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("invalid serve options or port; run ldm help")
	}
	var handler http.Handler
	var err error
	if *name != "" {
		handler, err = fixtureHandler(*name)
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
		if _, err := a.identity.Validate(ctx, key); err != nil {
			return err
		}
		service := &identityService{client: a.identity, key: key}
		prefs, e := server.NewMemoryPreferences(contract.Preferences{ContractVersion: contract.Version, Review: contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{}}})
		if e != nil {
			return e
		}
		handler, err = server.New(server.Options{Selectors: service, Maps: service, Preferences: prefs, Assets: web.Assets()})
		if err == nil {
			fmt.Fprintln(a.out, "Linear identity connected. Team, project and map loading are not available in this A1 build.")
		}
	}
	if err != nil {
		return err
	}
	return server.Run(ctx, handler, server.RunOptions{Port: *port, NoOpen: *noOpen, OpenBrowser: a.open, Output: a.out})
}

func (a application) auth(ctx context.Context, args []string) error {
	if len(args) != 1 || (args[0] != "set" && args[0] != "clear") {
		return errors.New("use ldm auth set or ldm auth clear; API keys are entered privately, never as arguments")
	}
	store, err := a.store()
	if err != nil {
		return err
	}
	if args[0] == "clear" {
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

// This A1 assembly exposes real identity only. A2 replaces it with the full
// loader/map services; unavailable selectors must never masquerade as empty data.
type identityService struct {
	client identityValidator
	key    []byte
}

func (s *identityService) Identity(ctx context.Context) (contract.Response[contract.Identity], error) {
	id, err := s.client.Validate(ctx, s.key)
	return contract.Response[contract.Identity]{Meta: contract.Metadata{ContractVersion: contract.Version, Source: "linear", FetchedAt: time.Now().UTC(), Warnings: []contract.Warning{}}, Data: id}, err
}

var errLoaderPending = errors.New("selector and map loading requires A2")

func (*identityService) Teams(context.Context) (contract.Response[[]contract.Team], error) {
	return contract.Response[[]contract.Team]{}, errLoaderPending
}
func (*identityService) Projects(context.Context, contract.ID) (contract.Response[[]contract.Project], error) {
	return contract.Response[[]contract.Project]{}, errLoaderPending
}
func (*identityService) Milestones(context.Context, contract.ID) (contract.Response[[]contract.Milestone], error) {
	return contract.Response[[]contract.Milestone]{}, errLoaderPending
}
func (*identityService) Map(context.Context, contract.MapRequest) (contract.MapSnapshot, error) {
	return contract.MapSnapshot{}, errLoaderPending
}

func fixtureHandler(name string) (http.Handler, error) {
	f, err := fixtures.Read(name)
	if err != nil {
		return nil, errors.New("unknown or invalid fixture; run ldm help")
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
