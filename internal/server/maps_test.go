package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
)

type stubLoader struct {
	identityErr error
	contract.Selectors
	mu    sync.Mutex
	input contract.GraphInput
	err   error
	calls int
	load  func(context.Context, contract.Selection) (contract.GraphInput, error)
}

func (l *stubLoader) Identity(ctx context.Context) (contract.Response[contract.Identity], error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	meta := l.input.Meta
	meta.Completeness = contract.Completeness{Issues: true, Relations: true, Endpoints: true}
	if l.identityErr != nil {
		return contract.Response[contract.Identity]{}, l.identityErr
	}
	return contract.Response[contract.Identity]{Meta: meta, Data: l.input.Identity}, ctx.Err()
}
func (l *stubLoader) Load(ctx context.Context, s contract.Selection) (contract.GraphInput, error) {
	l.mu.Lock()
	l.calls++
	input, err, load := l.input, l.err, l.load
	l.mu.Unlock()
	if load != nil {
		return load(ctx, s)
	}
	input.Selection = s
	return input, err
}

// These adapters intentionally avoid Lane 2 implementation. They pass metadata
// through and make review configuration visible so cache orchestration can be
// tested independently of graph correctness.
type stubBuilder struct{}

func (stubBuilder) Build(ctx context.Context, input contract.GraphInput) (contract.Graph, error) {
	nodes := []contract.Node{}
	for _, issue := range input.Issues {
		copy := issue
		nodes = append(nodes, contract.Node{ID: issue.ID, Issue: &copy})
	}
	return contract.Graph{Meta: input.Meta, Selection: input.Selection, Nodes: nodes, Edges: []contract.Edge{}}, ctx.Err()
}

type stubAnalyzer struct{}

func (stubAnalyzer) Analyze(ctx context.Context, g contract.Graph, review contract.ReviewConfig) (contract.MapSnapshot, error) {
	for n := range g.Nodes {
		if g.Nodes[n].Issue != nil {
			g.Nodes[n].Issue.Title = fmt.Sprint(review.StateIDsByTeam[g.Selection.TeamID])
		}
	}
	return contract.MapSnapshot{Graph: g, Cycles: []contract.Cycle{}, Counts: contract.Counts{Primary: len(g.Nodes)}, LongestChain: contract.LongestChain{NodeIDs: []contract.ID{}, EdgeIDs: []string{}}}, ctx.Err()
}
func mapSetup(t *testing.T) (*MapService, *stubLoader, *MemoryPreferences, contract.Selection) {
	t.Helper()
	fixture, err := fixtures.Read("reference")
	if err != nil {
		t.Fatal(err)
	}
	input := fixture.Cases[0].Input
	l := &stubLoader{input: input}
	prefs, _ := NewMemoryPreferences(contract.Preferences{ContractVersion: contract.Version, Review: contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{}}})
	service, err := NewMapService(l, stubBuilder{}, stubAnalyzer{}, prefs)
	if err != nil {
		t.Fatal(err)
	}
	return service, l, prefs, input.Selection
}
func TestCacheRefreshFailureRetainsOriginalTimeAndData(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint(partial), func(t *testing.T) {
			service, loader, _, selection := mapSetup(t)
			request := contract.MapRequest{Selection: selection}
			first, err := service.Map(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			timestamp, successful := first.Meta.FetchedAt, *first.Meta.LastSuccessfulAt
			// Caller mutation must not alter the stored graph.
			first.Nodes[0].Issue.Identifier = "modified"
			got, err := service.Map(context.Background(), request)
			if err != nil || loader.calls != 1 || got.Nodes[0].Issue.Identifier == "modified" {
				t.Fatal(err, loader.calls)
			}
			loader.input.Meta.FetchedAt = timestamp.Add(time.Hour)
			if partial {
				loader.input.Meta.Completeness.Relations = false
				loader.input.Meta.LastSuccessfulAt = nil
			} else {
				loader.err = errors.New("upstream lin_api_CANARY")
			}
			request.Refresh = true
			stale, err := service.Map(context.Background(), request)
			if err != nil || !stale.Meta.Stale || stale.Meta.FetchedAt != timestamp || !stale.Meta.LastSuccessfulAt.Equal(successful) || !stale.Meta.Completeness.Complete() || stale.Meta.Warnings[len(stale.Meta.Warnings)-1].Code != "refresh_failed" {
				t.Fatal(stale.Meta, err)
			}
			request.Refresh = false
			still, err := service.Map(context.Background(), request)
			if err != nil || !still.Meta.Stale || loader.calls != 2 || still.Meta.FetchedAt != timestamp {
				t.Fatal(still.Meta, err, loader.calls)
			}
			loader.err = nil
			loader.input.Meta.Completeness = contract.Completeness{Issues: true, Relations: true, Endpoints: true}
			next := loader.input.Meta.FetchedAt
			loader.input.Meta.LastSuccessfulAt = &next
			request.Refresh = true
			fresh, err := service.Map(context.Background(), request)
			if err != nil || fresh.Meta.Stale || fresh.Meta.FetchedAt != next {
				t.Fatal(fresh.Meta, err)
			}
		})
	}
}
func TestInitialPartialNeverBecomesSuccessfulCacheEntry(t *testing.T) {
	service, loader, _, selection := mapSetup(t)
	// Identity is complete; only Load is partial.
	input := loader.input
	input.Meta.Completeness.Endpoints = false
	input.Meta.LastSuccessfulAt = nil
	loader.load = func(_ context.Context, s contract.Selection) (contract.GraphInput, error) {
		input.Selection = s
		return input, nil
	}
	for range 2 {
		got, err := service.Map(context.Background(), contract.MapRequest{Selection: selection})
		if err != nil || got.Meta.Completeness.Complete() || got.Meta.LastSuccessfulAt != nil || got.Meta.Stale {
			t.Fatal(got.Meta, err)
		}
	}
	if loader.calls != 2 || len(service.cache) != 0 {
		t.Fatal("partial cached")
	}
}
func TestCacheSeparatesAccountsAndFullCanonicalSelection(t *testing.T) {
	service, loader, _, selection := mapSetup(t)
	scopes := []contract.Selection{selection, selection, selection, selection, selection}
	scopes[1].TeamID = "other-team"
	scopes[2].ProjectID = "other-project"
	scopes[3].Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m1", "m2"}}
	scopes[4].Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2", "m1", "m2"}, IncludeNoMilestone: true}
	for _, scope := range scopes {
		if _, err := service.Map(context.Background(), contract.MapRequest{Selection: scope}); err != nil {
			t.Fatal(err)
		}
	}
	if loader.calls != 5 {
		t.Fatal(loader.calls)
	}
	scopes[4].Milestones.IDs = []contract.ID{"m1", "m2"}
	_, _ = service.Map(context.Background(), contract.MapRequest{Selection: scopes[4]})
	if loader.calls != 5 {
		t.Fatal("canonical selection missed cache")
	}
	loader.input.Identity.User.ID = "new-user"
	_, _ = service.Map(context.Background(), contract.MapRequest{Selection: selection})
	loader.input.Identity.Workspace.ID = "new-workspace"
	_, _ = service.Map(context.Background(), contract.MapRequest{Selection: selection})
	if loader.calls != 7 {
		t.Fatal("account cache collision", loader.calls)
	}
	fresh, _ := NewMapService(loader, stubBuilder{}, stubAnalyzer{}, service.preferences)
	_, _ = fresh.Map(context.Background(), contract.MapRequest{Selection: selection})
	if loader.calls != 8 {
		t.Fatal("restart reused cache")
	}
}
func TestReviewChangesReanalyzeCachedData(t *testing.T) {
	service, loader, prefs, selection := mapSetup(t)
	first, err := service.Map(context.Background(), contract.MapRequest{Selection: selection})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := prefs.Load(context.Background())
	p.Review.StateIDsByTeam[selection.TeamID] = []contract.ID{"review-id"}
	_ = prefs.Save(context.Background(), p)
	second, err := service.Map(context.Background(), contract.MapRequest{Selection: selection})
	if err != nil || loader.calls != 1 || first.Nodes[0].Issue.Title == second.Nodes[0].Issue.Title || second.Nodes[0].Issue.Title != "[review-id]" {
		t.Fatal(err, loader.calls)
	}
}
func TestSupersededRequestCannotCommitEvenIfLoaderIgnoresCancellation(t *testing.T) {
	service, loader, _, selection := mapSetup(t)
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	input := loader.input
	var count int
	loader.load = func(ctx context.Context, s contract.Selection) (contract.GraphInput, error) {
		count++
		local := input
		local.Selection = s
		if count == 1 {
			entered <- ctx
			<-release
			local.Meta.FetchedAt = local.Meta.FetchedAt.Add(time.Hour)
		}
		return local, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.Map(context.Background(), contract.MapRequest{Selection: selection, Refresh: true})
		done <- err
	}()
	oldCtx := <-entered
	latest, err := service.Map(context.Background(), contract.MapRequest{Selection: selection, Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if oldCtx.Err() != context.Canceled {
		t.Fatal("old selection still active")
	}
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cached, err := service.Map(context.Background(), contract.MapRequest{Selection: selection})
	if err != nil || cached.Meta.FetchedAt != latest.Meta.FetchedAt || count != 2 {
		t.Fatal(err, count)
	}
}
func TestMapCancellationAndMismatchedAdapterResults(t *testing.T) {
	for _, mismatch := range []string{"identity", "selection", "cancellation"} {
		t.Run(mismatch, func(t *testing.T) {
			service, loader, _, selection := mapSetup(t)
			input := loader.input
			loader.load = func(ctx context.Context, s contract.Selection) (contract.GraphInput, error) {
				if mismatch == "identity" {
					input.Identity.User.ID = "wrong"
				}
				if mismatch == "selection" {
					input.Selection.ProjectID = "wrong"
				}
				if mismatch == "cancellation" {
					return input, context.Canceled
				}
				return input, nil
			}
			if _, err := service.Map(context.Background(), contract.MapRequest{Selection: selection}); err == nil {
				t.Fatal("accepted invalid result")
			}
			if len(service.cache) != 0 {
				t.Fatal("cached invalid result")
			}
		})
	}
}
func TestMapHTTPStaleAndPartialContracts(t *testing.T) {
	service, loader, prefs, selection := mapSetup(t)
	fixtureService, _ := fixtures.NewService("reference")
	// Keep assets fixture-only; no Lane 2/3 implementation is needed.
	handler, err := New(Options{Selectors: fixtureService, Maps: service, Preferences: prefs, Assets: fstestAssets()})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(contract.MapRequest{Selection: selection})
	first := requestHTTP(handler, "POST", "/api/v1/map", string(body))
	if first.Code != 200 {
		t.Fatal(first.Body.String())
	}
	loader.err = errors.New("lin_api_CANARY")
	body, _ = json.Marshal(contract.MapRequest{Selection: selection, Refresh: true})
	stale := requestHTTP(handler, "POST", "/api/v1/map", string(body))
	var got contract.MapSnapshot
	if stale.Code != 200 || json.Unmarshal(stale.Body.Bytes(), &got) != nil || !got.Meta.Stale || !reflect.DeepEqual(got.Selection, selection) {
		t.Fatal(stale.Body.String())
	}
}

func fstestAssets() fstest.MapFS { return fstest.MapFS{"index.html": {Data: []byte("fixture")}} }
func requestHTTP(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestUnknownIdentityFailureRevokesFallbackAndLoadTimeoutUsesPriorSnapshot(t *testing.T) {
	service, loader, _, selection := mapSetup(t)
	request := contract.MapRequest{Selection: selection}
	initial, err := service.Map(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	loader.identityErr = errors.New("unclassified identity failure")
	request.Refresh = true
	if _, err := service.Map(context.Background(), request); err == nil {
		t.Fatal("served unverified account data")
	}
	loader.identityErr = nil
	request.Refresh = false
	got, err := service.Map(context.Background(), request)
	if err != nil || !got.Meta.Stale || got.Meta.FetchedAt != initial.Meta.FetchedAt {
		t.Fatal(got.Meta, err)
	}
	loader.err = context.DeadlineExceeded
	request.Refresh = true
	got, err = service.Map(context.Background(), request)
	if err != nil || !got.Meta.Stale || got.Meta.FetchedAt != initial.Meta.FetchedAt {
		t.Fatal(got.Meta, err)
	}
}
func TestCacheIsBounded(t *testing.T) {
	service, _, _, selection := mapSetup(t)
	for n := 0; n < cacheCapacity+3; n++ {
		selection.ProjectID = contract.ID(fmt.Sprint("p-", n))
		if _, err := service.Map(context.Background(), contract.MapRequest{Selection: selection}); err != nil {
			t.Fatal(err)
		}
	}
	if len(service.cache) != cacheCapacity {
		t.Fatal(len(service.cache))
	}
}

func TestLateDifferentSelectionCannotReplaceLatest(t *testing.T) {
	service, loader, _, selection := mapSetup(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	input := loader.input
	loader.load = func(ctx context.Context, s contract.Selection) (contract.GraphInput, error) {
		local := input
		local.Selection = s
		if s.ProjectID == selection.ProjectID {
			close(entered)
			<-release
		}
		return local, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.Map(context.Background(), contract.MapRequest{Selection: selection})
		done <- err
	}()
	<-entered
	latest := selection
	latest.ProjectID = "latest-project"
	got, err := service.Map(context.Background(), contract.MapRequest{Selection: latest})
	if err != nil || got.Selection.ProjectID != "latest-project" {
		t.Fatal(got.Selection, err)
	}
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(service.cache) != 1 {
		t.Fatal("late scope cached", len(service.cache))
	}
}
