package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
	"github.com/nathjw/linear-dependency-map/internal/linear"
	"github.com/nathjw/linear-dependency-map/internal/server"
)

type memoryKeyring struct{ key []byte }

func (m *memoryKeyring) Get(context.Context, string, string) ([]byte, error) {
	if m.key == nil {
		return nil, credentials.ErrKeyMissing
	}
	return bytes.Clone(m.key), nil
}
func (m *memoryKeyring) Set(_ context.Context, _, _ string, key []byte) error {
	m.key = bytes.Clone(key)
	return nil
}
func (m *memoryKeyring) Delete(context.Context, string, string) error { m.key = nil; return nil }

type capture struct {
	mu      sync.Mutex
	buffer  bytes.Buffer
	pending string
	urls    chan string
}

func (c *capture) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.buffer.Write(b)
	// os/exec copies a byte stream: one Write may join multiple child writes,
	// or split a URL. Detect startup only after receiving its complete line.
	c.pending += string(b)
	for {
		line, rest, complete := strings.Cut(c.pending, "\n")
		if !complete {
			break
		}
		c.pending = rest
		if strings.HasPrefix(line, "http://") {
			c.urls <- strings.TrimSpace(line)
		}
	}
	return n, err
}
func (c *capture) String() string { c.mu.Lock(); defer c.mu.Unlock(); return c.buffer.String() }

func TestCaptureStartupURLAcrossPipeChunks(t *testing.T) {
	for _, chunks := range [][]string{
		{"Connected to Linear.\nhttp://127.0.0.1:12345\n"},
		{"Connected to Lin", "ear.\nht", "tp://127.0.0.1:", "12345", "\n"},
		{"http://127.0.0.", "1:12345\n"},
	} {
		output := &capture{urls: make(chan string, 1)}
		for i, chunk := range chunks {
			if _, err := output.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
			if i < len(chunks)-1 {
				select {
				case <-output.urls:
					t.Fatal("announced an incomplete URL")
				default:
				}
			}
		}
		select {
		case url := <-output.urls:
			if url != "http://127.0.0.1:12345" {
				t.Fatalf("incorrect startup URL: %q", url)
			}
		default:
			t.Fatalf("startup URL lost across chunks: %q", chunks)
		}
		if output.String() != strings.Join(chunks, "") {
			t.Fatal("captured output changed")
		}
	}
}

func newTestApp(t *testing.T) (application, *credentials.FileStore, *capture) {
	t.Helper()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "good-secret", "replacement-secret":
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte("LDMTeams")) {
				fmt.Fprint(w, `{"data":{"teams":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}`)
				return
			}
			fmt.Fprint(w, `{"data":{"viewer":{"id":"user","name":"User"},"organization":{"id":"workspace","name":"Workspace"}}}`)
		default:
			w.WriteHeader(401)
			fmt.Fprint(w, "rejected: "+r.Header.Get("Authorization"))
		}
	}))
	t.Cleanup(endpoint.Close)
	dir := filepath.Join(t.TempDir(), ".ldm")
	store, err := credentials.NewFileStore(dir, &memoryKeyring{})
	if err != nil {
		t.Fatal(err)
	}
	output := &capture{urls: make(chan string, 1)}
	return application{
		preferences:   func() (contract.PreferenceStore, error) { return server.NewFilePreferences(dir) },
		linearOptions: linear.ClientOptions{HTTP: endpoint.Client(), Endpoint: endpoint.URL},
		store:         func() (credentials.Store, error) { return store, nil },
		prompt:        func(context.Context) ([]byte, error) { return []byte("good-secret"), nil },
		identity:      &linear.IdentityClient{HTTP: endpoint.Client(), Endpoint: endpoint.URL},
		out:           output, open: func(context.Context, string) error { return nil },
	}, store, output
}
func TestAuthSetInvalidReplacementPreservesOldAndClear(t *testing.T) {
	app, store, output := newTestApp(t)
	if err := app.run(context.Background(), []string{"auth", "set"}); err != nil {
		t.Fatal(err)
	}
	app.prompt = func(context.Context) ([]byte, error) { return []byte("bad-secret"), nil }
	err := app.run(context.Background(), []string{"auth", "set"})
	if !errors.Is(err, linear.ErrRejected) {
		t.Fatal(err)
	}
	key, e := store.Load(context.Background())
	if e != nil || string(key) != "good-secret" {
		t.Fatal("invalid replacement destroyed credential")
	}
	if strings.Contains(output.String()+err.Error(), "bad-secret") || strings.Contains(output.String(), "good-secret") {
		t.Fatal("secret exposed")
	}
	app.prompt = func(context.Context) ([]byte, error) { return []byte(" replacement-secret \n"), nil }
	if err := app.run(context.Background(), []string{"auth", "set"}); err != nil {
		t.Fatal(err)
	}
	key, e = store.Load(context.Background())
	if e != nil || string(key) != "replacement-secret" {
		t.Fatal("replacement failed")
	}
	if err := app.run(context.Background(), []string{"auth", "clear"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background()); !errors.Is(err, credentials.ErrMissing) {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Restart") || !strings.Contains(output.String(), "not been revoked") {
		t.Fatal("missing lifecycle guidance")
	}
}
func TestLiveServeKeepsCredentialBackendOnlyUntilRestart(t *testing.T) {
	app, store, output := newTestApp(t)
	if err := app.run(context.Background(), []string{"auth", "set"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.run(ctx, []string{"serve", "--port", "0", "--no-open"}) }()
	var url string
	select {
	case url = <-output.urls:
	case err := <-done:
		t.Fatalf("startup: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timeout")
	}
	client := &http.Client{Timeout: time.Second}
	check := func(path string, status int) {
		t.Helper()
		r, err := client.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != status {
			t.Fatalf("%s status %d", path, r.StatusCode)
		}
		if bytes.Contains(b, []byte("good-secret")) {
			t.Fatal("secret in browser payload")
		}
	}
	check("/api/v1/identity", 200)
	check("/api/v1/teams", 200)
	check("/api/v1/demo", 404)
	if err := store.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	check("/api/v1/identity", 200) // Loaded process state survives local clear.
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := app.run(context.Background(), []string{"serve", "--no-open"}); !errors.Is(err, credentials.ErrMissing) {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "good-secret") {
		t.Fatal("secret in logs")
	}
}
func TestMissingCredentialDefaultPortAndOptions(t *testing.T) {
	app, _, output := newTestApp(t)
	if err := app.run(context.Background(), []string{"serve"}); !errors.Is(err, credentials.ErrMissing) || !strings.Contains(err.Error(), "ldm auth set") {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"auth", "set", "argument-secret"}, {"auth", "clear", "argument-secret"}, {"serve", "--port", "argument-secret"}, {"serve", "--credential=argument-secret"}, {"serve", "--port", "65536"}, {"serve", "extra"}} {
		err := app.run(context.Background(), args)
		if err == nil || strings.Contains(err.Error()+output.String(), "argument-secret") {
			t.Fatalf("argument handling: %v", err)
		}
	}
	// Occupying 8787 proves the default is used and never silently falls back.
	l, err := server.Listen(8787)
	if err == nil {
		defer l.Close()
	}
	if err := app.run(context.Background(), []string{"serve", "--fixture", "reference", "--no-open"}); err == nil || !strings.Contains(err.Error(), "127.0.0.1:8787") {
		t.Fatalf("default port: %v", err)
	}
}
func TestFixtureModeDoesNotTouchCredentialStore(t *testing.T) {
	app, _, output := newTestApp(t)
	app.preferences = func() (contract.PreferenceStore, error) {
		t.Error("fixture accessed persisted preferences")
		return nil, errors.New("unexpected")
	}
	app.store = func() (credentials.Store, error) {
		t.Error("fixture accessed credentials")
		return nil, errors.New("unexpected")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.run(ctx, []string{"serve", "--fixture", "reference", "--port", "0", "--no-open"}) }()
	select {
	case <-output.urls:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timeout")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestHiddenInputRejectsPipes(t *testing.T) {
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var out bytes.Buffer
	if _, err := credentials.ReadHidden(context.Background(), in, &out); err == nil {
		t.Fatal("accepted nonterminal input")
	}
}
