package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/linear"
)

// Exercise the real identity HTTP transport while graph loading/analysis stay
// independent of Lane 2. The immutable client retains a single credential.
type identityHTTPLoader struct {
	*stubLoader
	client *linear.Client
}

func (l *identityHTTPLoader) Identity(ctx context.Context) (contract.Response[contract.Identity], error) {
	return l.client.Identity(ctx)
}

type identityHTTPFixture struct {
	mu       sync.Mutex
	status   int
	identity contract.Identity
	calls    int
	body     string
}

func (f *identityHTTPFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.body != "" {
		fmt.Fprint(w, f.body)
		return
	}
	if f.status != 200 {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(f.status)
		fmt.Fprint(w, "upstream private error")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"viewer": f.identity.User, "organization": f.identity.Workspace}})
}
func (f *identityHTTPFixture) setStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}
func (f *identityHTTPFixture) setIdentity(identity contract.Identity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identity = identity
}
func identityMapSetup(t *testing.T) (*MapService, *stubLoader, *identityHTTPFixture, contract.Selection, *httptest.Server) {
	t.Helper()
	_, stub, prefs, selection := mapSetup(t)
	fixture := &identityHTTPFixture{status: 200, identity: stub.input.Identity}
	upstream := httptest.NewServer(http.HandlerFunc(fixture.serve))
	t.Cleanup(upstream.Close)
	client, err := linear.NewClient([]byte("lin_api_CANARY"), linear.ClientOptions{HTTP: upstream.Client(), Endpoint: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	loader := &identityHTTPLoader{stubLoader: stub, client: client}
	service, err := NewMapService(loader, stubBuilder{}, stubAnalyzer{}, prefs)
	if err != nil {
		t.Fatal(err)
	}
	return service, stub, fixture, selection, upstream
}
func TestIdentityHTTPOutageReturnsMatchingStaleSelections(t *testing.T) {
	for _, outage := range []string{"503", "429", "disconnected"} {
		t.Run(outage, func(t *testing.T) {
			service, loader, upstream, selection, httpServer := identityMapSetup(t)
			other := selection
			other.ProjectID = "second-project"
			original := map[contract.ID]contract.MapSnapshot{}
			for _, scope := range []contract.Selection{selection, other} {
				got, err := service.Map(context.Background(), contract.MapRequest{Selection: scope})
				if err != nil {
					t.Fatal(err)
				}
				original[scope.ProjectID] = got
			}
			if outage == "503" {
				upstream.setStatus(503)
			} else if outage == "429" {
				upstream.setStatus(429)
			} else {
				httpServer.Close()
			}
			for _, refresh := range []bool{true, false} {
				for _, scope := range []contract.Selection{selection, other} {
					got, err := service.Map(context.Background(), contract.MapRequest{Selection: scope, Refresh: refresh})
					if err != nil {
						t.Fatalf("cached selection unavailable during identity outage: %v", err)
					}
					before := original[scope.ProjectID]
					if !got.Meta.Stale || got.Selection.ProjectID != scope.ProjectID || !got.Meta.FetchedAt.Equal(before.Meta.FetchedAt) || got.Meta.LastSuccessfulAt == nil || !got.Meta.LastSuccessfulAt.Equal(*before.Meta.LastSuccessfulAt) || len(got.Meta.Warnings) == 0 || got.Meta.Warnings[len(got.Meta.Warnings)-1].Code != "refresh_failed" {
						t.Fatal(got.Meta, got.Selection)
					}
				}
			}
			missing := selection
			missing.ProjectID = "never-cached"
			if _, err := service.Map(context.Background(), contract.MapRequest{Selection: missing}); err == nil {
				t.Fatal("invented snapshot for uncached selection")
			}
			if loader.calls != 2 {
				t.Fatal("attempted load without live identity", loader.calls)
			}
		})
	}
}
func TestIdentityRejectionDisablesFallbackUntilVerifiedAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"401", 401, ""}, {"403", 403, ""},
		{"graphql authentication", 200, `{"errors":[{"extensions":{"code":"UNAUTHENTICATED"}}]}`},
		{"graphql permission", 200, `{"errors":[{"extensions":{"code":"FORBIDDEN"}}]}`},
		{"malformed identity", 200, `{"data":{"viewer":{},"organization":{}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _, upstream, selection, _ := identityMapSetup(t)
			request := contract.MapRequest{Selection: selection}
			if _, err := service.Map(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			upstream.setStatus(tc.status)
			upstream.mu.Lock()
			upstream.body = tc.body
			upstream.mu.Unlock()
			if _, err := service.Map(context.Background(), request); err == nil {
				t.Fatal("served rejected credential's cache")
			}
			upstream.mu.Lock()
			upstream.body = ""
			upstream.mu.Unlock()
			upstream.setStatus(503)
			if _, err := service.Map(context.Background(), request); err == nil {
				t.Fatal("restored unverified account fallback after rejection")
			}
			upstream.setStatus(200)
			got, err := service.Map(context.Background(), request)
			if err != nil || !got.Meta.Stale {
				t.Fatal(got.Meta, err)
			}
		})
	}
}
func TestIdentityOutageDoesNotCrossAccountOrServiceLifetime(t *testing.T) {
	service, loader, upstream, selection, _ := identityMapSetup(t)
	request := contract.MapRequest{Selection: selection}
	if _, err := service.Map(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	changed := loader.input.Identity
	changed.User.ID = "other-user"
	changed.Workspace.ID = "other-workspace"
	upstream.setIdentity(changed)
	loader.input.Identity = changed
	loader.err = errors.New("new account load failed")
	if _, err := service.Map(context.Background(), request); err == nil {
		t.Fatal("served previous account after change")
	}
	upstream.setStatus(503)
	if _, err := service.Map(context.Background(), request); err == nil {
		t.Fatal("outage fell back across accounts")
	}
	fresh, _ := NewMapService(service.loader, stubBuilder{}, stubAnalyzer{}, service.preferences)
	if _, err := fresh.Map(context.Background(), request); err == nil {
		t.Fatal("new service reused old identity or cache")
	}
}

func TestIdentityOutageLocalHTTPResponsePreservesSnapshot(t *testing.T) {
	service, loader, upstream, selection, _ := identityMapSetup(t)
	handler, err := New(Options{Selectors: service.loader, Maps: service, Preferences: service.preferences, Assets: fstestAssets()})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(contract.MapRequest{Selection: selection})
	initial := requestHTTP(handler, "POST", "/api/v1/map", string(body))
	var before contract.MapSnapshot
	if initial.Code != 200 || json.Unmarshal(initial.Body.Bytes(), &before) != nil {
		t.Fatal(initial.Body.String())
	}
	upstream.setStatus(503)
	for _, refresh := range []bool{true, false} {
		body, _ = json.Marshal(contract.MapRequest{Selection: selection, Refresh: refresh})
		response := requestHTTP(handler, "POST", "/api/v1/map", string(body))
		var got contract.MapSnapshot
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil || !got.Meta.Stale || !got.Meta.FetchedAt.Equal(before.Meta.FetchedAt) || !got.Meta.LastSuccessfulAt.Equal(*before.Meta.LastSuccessfulAt) || len(got.Nodes) != len(before.Nodes) {
			t.Fatal(response.Body.String())
		}
		if strings.Contains(response.Body.String(), "private error") || strings.Contains(response.Body.String(), "lin_api_CANARY") {
			t.Fatal("upstream diagnostics escaped")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Map(ctx, contract.MapRequest{Selection: selection}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation returned cached data", err)
	}
	upstream.setStatus(200)
	recovered, err := service.Map(context.Background(), contract.MapRequest{Selection: selection, Refresh: true})
	if err != nil || recovered.Meta.Stale || loader.calls != 2 {
		t.Fatal(recovered.Meta, loader.calls, err)
	}
}
func TestLoadIdentityMismatchOrRejectionRevokesFallback(t *testing.T) {
	for _, failure := range []string{"mismatch", "rejection"} {
		t.Run(failure, func(t *testing.T) {
			service, loader, upstream, selection, _ := identityMapSetup(t)
			request := contract.MapRequest{Selection: selection}
			if _, err := service.Map(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			if failure == "mismatch" {
				loader.input.Identity.User.ID = "changed-during-load"
			} else {
				loader.err = linear.ErrRejected
			}
			request.Refresh = true
			if _, err := service.Map(context.Background(), request); err == nil {
				t.Fatal("served cache after invalid load identity")
			}
			upstream.setStatus(503)
			request.Refresh = false
			if _, err := service.Map(context.Background(), request); err == nil {
				t.Fatal("restored fallback after invalid load identity")
			}
		})
	}
}
