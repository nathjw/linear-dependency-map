package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/linear"
	"github.com/nathjw/linear-dependency-map/internal/server"
)

const integrationSecret = "lin_api_SYNTHETIC_I1_ONLY"

// This fake lives only in the test executable. It serves upstream wire data,
// never precomputed maps: the real loader, builder and analyzer must agree with
// F0's independent expected outputs. No endpoint override exists in the CLI.
type integrationLinear struct {
	*httptest.Server
	status    atomic.Int32
	loads     atomic.Int32
	holdNext  atomic.Bool
	entered   chan struct{}
	cancelled chan struct{}
}

func newIntegrationLinear(t *testing.T, f fixtures.Fixture, c fixtures.Case) *integrationLinear {
	t.Helper()
	upstream := &integrationLinear{entered: make(chan struct{}, 1), cancelled: make(chan struct{}, 1)}
	conn := func(nodes any, complete bool) any {
		return map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": !complete, "endCursor": nil}}
	}
	ref := func(id *contract.ID) any {
		if id == nil {
			return nil
		}
		return map[string]any{"id": *id}
	}
	issueJSON := func(i contract.Issue) any {
		var archive any
		if i.Archived {
			archive = i.UpdatedAt
		}
		return map[string]any{"id": i.ID, "identifier": i.Identifier, "title": i.Title, "url": i.URL, "team": map[string]any{"id": i.TeamID}, "project": ref(i.ProjectID), "projectMilestone": ref(i.MilestoneID), "state": i.State, "assignee": i.Assignee, "archivedAt": archive, "updatedAt": i.UpdatedAt}
	}
	upstream.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Header.Get("Authorization") != integrationSecret || bytes.Contains(raw, []byte(integrationSecret)) {
			t.Error("upstream credential boundary violated")
			w.WriteHeader(401)
			return
		}
		if status := upstream.status.Load(); status != 0 {
			w.Header().Set("Retry-After", "60") // deterministic outage; no retry wait
			w.WriteHeader(int(status))
			fmt.Fprint(w, "upstream secret: "+integrationSecret)
			return
		}
		var request struct {
			Query     string
			Variables struct {
				ID     contract.ID
				Filter struct {
					Team    struct{ ID struct{ Eq contract.ID } }
					Project struct{ ID struct{ Eq contract.ID } }
					Or      []struct {
						ProjectMilestone struct {
							ID   struct{ In []contract.ID }
							Null bool
						}
					}
				}
			}
		}
		if json.Unmarshal(raw, &request) != nil || !strings.HasPrefix(request.Query, "query LDM") || strings.Contains(request.Query, "mutation") {
			t.Error("unexpected upstream operation")
			w.WriteHeader(400)
			return
		}
		id, rows := request.Variables.ID, []any{}
		var data any
		switch {
		case strings.Contains(request.Query, "LDMIdentity"):
			data = map[string]any{"viewer": f.Catalog.Identity.User, "organization": f.Catalog.Identity.Workspace}
		case strings.Contains(request.Query, "LDMTeams("):
			data = map[string]any{"teams": conn(f.Catalog.Teams, true)}
		case strings.Contains(request.Query, "LDMProjects("):
			for _, p := range f.Catalog.Projects {
				if slices.Contains(p.TeamIDs, id) {
					rows = append(rows, p)
				}
			}
			data = map[string]any{"team": map[string]any{"projects": conn(rows, true)}}
		case strings.Contains(request.Query, "LDMProjectTeams("):
			for _, p := range f.Catalog.Projects {
				if p.ID == id {
					for _, team := range p.TeamIDs {
						rows = append(rows, map[string]any{"id": team})
					}
				}
			}
			data = map[string]any{"project": map[string]any{"teams": conn(rows, true)}}
		case strings.Contains(request.Query, "LDMMilestones("):
			for _, m := range f.Catalog.Milestones {
				if m.ProjectID == id {
					rows = append(rows, map[string]any{"id": m.ID, "name": m.Name, "project": map[string]any{"id": m.ProjectID}})
				}
			}
			data = map[string]any{"project": map[string]any{"projectMilestones": conn(rows, true)}}
		case strings.Contains(request.Query, "LDMIssues("):
			upstream.loads.Add(1)
			if upstream.holdNext.Swap(false) {
				upstream.entered <- struct{}{}
				<-r.Context().Done()
				upstream.cancelled <- struct{}{}
				return
			}
			filter := request.Variables.Filter
			if filter.Team.ID.Eq == "" || filter.Project.ID.Eq == "" || !strings.Contains(request.Query, "includeArchived: false") {
				t.Error("unscoped issue query")
			}
			for _, i := range c.Input.Issues {
				if i.Archived || i.TeamID != filter.Team.ID.Eq || i.ProjectID == nil || *i.ProjectID != filter.Project.ID.Eq {
					continue
				}
				matches := len(filter.Or) == 0
				for _, choice := range filter.Or {
					if (i.MilestoneID == nil && choice.ProjectMilestone.Null) || (i.MilestoneID != nil && slices.Contains(choice.ProjectMilestone.ID.In, *i.MilestoneID)) {
						matches = true
					}
				}
				if matches {
					rows = append(rows, issueJSON(i))
				}
			}
			data = map[string]any{"issues": conn(rows, c.Input.Meta.Completeness.Issues)}
		case strings.Contains(request.Query, "LDMEndpoint("):
			var found any
			for _, i := range c.Input.Issues {
				if i.ID == id {
					found = issueJSON(i)
				}
			}
			data = map[string]any{"issue": found}
		case strings.Contains(request.Query, "LDMRelations(") || strings.Contains(request.Query, "LDMInverseRelations("):
			view := "relations"
			if strings.Contains(request.Query, "LDMInverseRelations(") {
				view = "inverseRelations"
			}
			seen := map[contract.ID]bool{}
			for _, rel := range c.Input.Relations {
				if seen[rel.ID] || (view == "relations" && rel.IssueID != id) || (view == "inverseRelations" && rel.RelatedIssueID != id) {
					continue
				}
				seen[rel.ID] = true
				rows = append(rows, map[string]any{"id": rel.ID, "type": rel.Type, "issue": map[string]any{"id": rel.IssueID}, "relatedIssue": map[string]any{"id": rel.RelatedIssueID}})
			}
			data = map[string]any{"issue": map[string]any{view: conn(rows, c.Input.Meta.Completeness.Relations)}}
		default:
			t.Error("unknown GraphQL operation")
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func integrationApp(t *testing.T, dir, endpoint string, ring credentials.Keyring, output io.Writer) application {
	t.Helper()
	return application{
		store:         func() (credentials.Store, error) { return credentials.NewFileStore(dir, ring) },
		preferences:   func() (contract.PreferenceStore, error) { return server.NewFilePreferences(dir) },
		prompt:        func(context.Context) ([]byte, error) { return []byte(integrationSecret), nil },
		identity:      &linear.IdentityClient{HTTP: &http.Client{Timeout: time.Second}, Endpoint: endpoint},
		linearOptions: linear.ClientOptions{Endpoint: endpoint}, out: output,
	}
}
func startIntegrationApp(t *testing.T, app application, output *capture) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.run(ctx, []string{"serve", "--port", "0", "--no-open"}) }()
	stopped := false
	stop := func() {
		t.Helper()
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(8 * time.Second):
			t.Error("shutdown timed out")
		}
	}
	t.Cleanup(stop)
	select {
	case url := <-output.urls:
		return url, stop
	case err := <-done:
		stopped = true
		cancel()
		t.Fatalf("serve: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timeout")
	}
	return "", stop
}
func integrationRequest(t *testing.T, url, method, path string, body any, status int, out any) []byte {
	t.Helper()
	var b []byte
	if body != nil {
		var err error
		b, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, url+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	b, err = io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("%s: status %d, want %d: %s", path, response.StatusCode, status, b)
	}
	if bytes.Contains(b, []byte(integrationSecret)) {
		t.Fatal("credential exposed in browser response")
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	return b
}
func fixtureForIntegration(t *testing.T, name string) fixtures.Fixture {
	t.Helper()
	f, err := fixtures.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func TestIntegratedGraphsMatchFixtureOracles(t *testing.T) {
	for _, name := range []string{"reference", "no-milestone", "shared-project", "workflow-states", "external-unreadable", "cycles", "tied-chains", "duplicate-inverse", "isolated", "empty", "partial"} {
		f := fixtureForIntegration(t, name)
		for _, c := range f.Cases {
			t.Run(name+"/"+c.Name, func(t *testing.T) {
				upstream := newIntegrationLinear(t, f, c)
				output := &capture{urls: make(chan string, 1)}
				app := integrationApp(t, filepath.Join(t.TempDir(), ".ldm"), upstream.URL, &memoryKeyring{}, output)
				if err := app.run(context.Background(), []string{"auth", "set"}); err != nil {
					t.Fatal(err)
				}
				prefs, _ := app.preferences()
				if err := prefs.Save(context.Background(), contract.Preferences{ContractVersion: contract.Version, Selection: &c.Input.Selection, Review: c.Input.Review}); err != nil {
					t.Fatal(err)
				}
				url, _ := startIntegrationApp(t, app, output)
				var got contract.MapSnapshot
				integrationRequest(t, url, "POST", "/api/v1/map", contract.MapRequest{Selection: c.Input.Selection}, 200, &got)
				// Timestamps/source/warning text originate upstream, not in recorded fixtures.
				if got.Meta.Source != contract.SourceLinear || got.Meta.Completeness != c.Expected.Meta.Completeness {
					t.Fatalf("incorrect metadata: %+v", got.Meta)
				}
				if !reflect.DeepEqual(got.Nodes, c.Expected.Nodes) || !reflect.DeepEqual(got.Edges, c.Expected.Edges) || !reflect.DeepEqual(got.Cycles, c.Expected.Cycles) || !reflect.DeepEqual(got.LongestChain, c.Expected.LongestChain) || got.Counts != c.Expected.Counts || !reflect.DeepEqual(got.Selection, c.Expected.Selection) {
					encoded, _ := json.Marshal(got)
					t.Fatalf("integrated result differs from %s/%s oracle: %s", name, c.Name, encoded)
				}
				if strings.Contains(output.String(), integrationSecret) {
					t.Fatal("credential exposed in logs")
				}
			})
		}
	}
}

func TestIntegratedRefreshRejectionCancellationAndShutdown(t *testing.T) {
	f := fixtureForIntegration(t, "no-milestone")
	upstream := newIntegrationLinear(t, f, f.Cases[0])
	output := &capture{urls: make(chan string, 1)}
	app := integrationApp(t, filepath.Join(t.TempDir(), ".ldm"), upstream.URL, &memoryKeyring{}, output)
	if err := app.run(context.Background(), []string{"auth", "set"}); err != nil {
		t.Fatal(err)
	}
	url, stop := startIntegrationApp(t, app, output)
	request := contract.MapRequest{Selection: f.Cases[0].Input.Selection}
	var first, cached, fresh, stale contract.MapSnapshot
	integrationRequest(t, url, "POST", "/api/v1/map", request, 200, &first)
	integrationRequest(t, url, "POST", "/api/v1/map", request, 200, &cached)
	if !reflect.DeepEqual(first, cached) || upstream.loads.Load() != 1 {
		t.Fatal("cache changed snapshot or refetched")
	}
	request.Refresh = true
	integrationRequest(t, url, "POST", "/api/v1/map", request, 200, &fresh)
	if !fresh.Meta.FetchedAt.After(first.Meta.FetchedAt) || upstream.loads.Load() != 2 {
		t.Fatal("explicit refresh did not reload")
	}
	upstream.status.Store(503)
	integrationRequest(t, url, "POST", "/api/v1/map", request, 200, &stale)
	if !stale.Meta.Stale || !stale.Meta.FetchedAt.Equal(fresh.Meta.FetchedAt) || !reflect.DeepEqual(stale.Meta.LastSuccessfulAt, fresh.Meta.LastSuccessfulAt) {
		t.Fatal("stale refresh lost original times")
	}
	upstream.status.Store(401)
	integrationRequest(t, url, "POST", "/api/v1/map", request, 503, nil)
	upstream.status.Store(0)
	upstream.holdNext.Store(true)
	oldDone := make(chan struct{})
	// Use no testing Fatal calls in this goroutine; validate the result after join.
	oldResult := make(chan int, 1)
	go func() {
		defer close(oldDone)
		raw, _ := json.Marshal(request)
		resp, err := http.Post(url+"/api/v1/map", "application/json", bytes.NewReader(raw))
		if err != nil {
			oldResult <- 0
			return
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		oldResult <- resp.StatusCode
	}()
	select {
	case <-upstream.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("load never entered")
	}
	newer := contract.MapRequest{Selection: f.Cases[3].Input.Selection}
	var latest contract.MapSnapshot
	integrationRequest(t, url, "POST", "/api/v1/map", newer, 200, &latest)
	select {
	case <-upstream.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("superseded upstream load not cancelled")
	}
	<-oldDone
	if <-oldResult != 503 || latest.Counts.Primary != 1 || latest.Nodes[0].ID != "n" {
		t.Fatal("rapid selection published wrong result")
	}
	// Shutdown must cancel an active upstream query as well as close the listener.
	upstream.holdNext.Store(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		raw, _ := json.Marshal(request)
		resp, err := http.Post(url+"/api/v1/map", "application/json", bytes.NewReader(raw))
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	select {
	case <-upstream.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown load never entered")
	}
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request survived shutdown")
	}
	if resp, err := http.Get(url); err == nil {
		resp.Body.Close()
		t.Fatal("listener survived shutdown")
	}
	if strings.Contains(output.String(), integrationSecret) {
		t.Fatal("credential exposed in logs")
	}
}

// File-backed fake keyring for restart tests ONLY. The synthetic encryption key
// lives outside .ldm in a temporary test directory; production always uses OSKeyring.
type processTestKeyring struct{ path string }

func (r processTestKeyring) Get(context.Context, string, string) ([]byte, error) {
	if _, err := os.Stat(r.path + ".locked"); err == nil {
		return nil, credentials.ErrKeyLocked
	}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		err = credentials.ErrKeyMissing
	}
	return b, err
}
func (r processTestKeyring) Set(_ context.Context, _, _ string, b []byte) error {
	return os.WriteFile(r.path, b, 0600)
}
func (r processTestKeyring) Delete(context.Context, string, string) error {
	err := os.Remove(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return credentials.ErrKeyMissing
	}
	return err
}

// Invoked as a fresh OS process by the restart test, never in the product binary.
func TestIntegrationProcess(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) < index+4 {
		t.Skip("subprocess helper")
	}
	args := os.Args[index+1:]
	app := integrationApp(t, filepath.Join(args[0], ".ldm"), args[1], processTestKeyring{filepath.Join(args[0], "fake-keyring")}, os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.run(ctx, args[2:]); err != nil {
		t.Fatal(err)
	}
}
func integrationCommand(t *testing.T, dir, endpoint string, args ...string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command(executable, append([]string{"-test.run=^TestIntegrationProcess$", "--", dir, endpoint}, args...)...)
}
func TestIntegratedCredentialProcessRestart(t *testing.T) {
	f := fixtureForIntegration(t, "no-milestone")
	upstream := newIntegrationLinear(t, f, f.Cases[0])
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		t.Helper()
		b, err := integrationCommand(t, dir, upstream.URL, args...).CombinedOutput()
		if bytes.Contains(b, []byte(integrationSecret)) {
			t.Fatal("secret exposed in subprocess output")
		}
		return string(b), err
	}
	if out, err := run("auth", "set"); err != nil {
		t.Fatal(out, err)
	}
	encrypted, err := os.ReadFile(filepath.Join(dir, ".ldm", "credentials.enc"))
	if err != nil || bytes.Contains(encrypted, []byte(integrationSecret)) {
		t.Fatal("credential missing or unencrypted")
	}
	start := func() (string, func()) {
		t.Helper()
		output := &capture{urls: make(chan string, 1)}
		cmd := integrationCommand(t, dir, upstream.URL, "serve", "--port", "0", "--no-open")
		cmd.Stdout, cmd.Stderr = output, output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		stopped := false
		stop := func() {
			t.Helper()
			if stopped {
				return
			}
			stopped = true
			cmd.Process.Signal(os.Interrupt)
			select {
			case err := <-done:
				if err != nil {
					t.Error(err, output.String())
				}
			case <-time.After(8 * time.Second):
				cmd.Process.Kill()
				<-done
				t.Error("process did not stop")
			}
			if strings.Contains(output.String(), integrationSecret) {
				t.Error("secret in process logs")
			}
		}
		t.Cleanup(stop)
		select {
		case url := <-output.urls:
			return url, stop
		case err := <-done:
			stopped = true
			t.Fatalf("process startup: %v %s", err, output.String())
		case <-time.After(5 * time.Second):
			t.Fatalf("process startup timeout; captured output: %s", output.String())
		}
		return "", stop
	}
	url, stop := start()
	for _, path := range []string{"/api/v1/identity", "/api/v1/teams", "/api/v1/projects?teamId=team-a", "/api/v1/milestones?projectId=project-a", "/", "/app.js", "/graph.js", "/layout-worker.js", "/vendor/dagre-1.1.8.min.js"} {
		integrationRequest(t, url, "GET", path, nil, 200, nil)
	}
	integrationRequest(t, url, "GET", "/api/v1/demo", nil, 404, nil)
	prefs := contract.Preferences{ContractVersion: contract.Version, Selection: &f.Cases[3].Input.Selection, Review: contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{"team-a": {"state-started"}}}}
	integrationRequest(t, url, "PUT", "/api/v1/preferences", prefs, 200, nil)
	var first contract.MapSnapshot
	integrationRequest(t, url, "POST", "/api/v1/map", contract.MapRequest{Selection: *prefs.Selection}, 200, &first)
	stop()
	url, stop = start()
	var restored contract.Preferences
	integrationRequest(t, url, "GET", "/api/v1/preferences", nil, 200, &restored)
	if !reflect.DeepEqual(prefs, restored) {
		t.Fatal("preferences did not survive restart")
	}
	var second contract.MapSnapshot
	integrationRequest(t, url, "POST", "/api/v1/map", contract.MapRequest{Selection: *restored.Selection}, 200, &second)
	if second.Counts.Primary != 1 || second.Nodes[0].ID != "n" || !second.Meta.FetchedAt.After(first.Meta.FetchedAt) || upstream.loads.Load() != 2 {
		t.Fatal("restarted process did not reload its own selection/cache")
	}
	stop()
	upstream.status.Store(401)
	if out, err := run("serve", "--no-open"); err == nil || !strings.Contains(out, "Linear rejected") || strings.Contains(out, "http://") {
		t.Fatal("rejected key did not prevent startup", out)
	}
	upstream.status.Store(0)
	if err := os.WriteFile(filepath.Join(dir, "fake-keyring.locked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("serve", "--no-open"); err == nil || !strings.Contains(out, "unlock your login keyring") || strings.Contains(out, "http://") {
		t.Fatal("locked keyring did not prevent startup", out)
	}
	if err := os.Remove(filepath.Join(dir, "fake-keyring.locked")); err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(encrypted, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["ciphertext"] = "AAAA"
	tampered, _ := json.Marshal(envelope)
	if err := os.WriteFile(filepath.Join(dir, ".ldm", "credentials.enc"), tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("serve", "--no-open"); err == nil || !strings.Contains(out, "corrupt") || strings.Contains(out, "http://") {
		t.Fatal("tampering did not prevent startup", out)
	}
	if out, err := run("auth", "clear"); err != nil {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ldm", "config.json")); err != nil {
		t.Fatal("clear removed preferences")
	}
	if _, err := os.Stat(filepath.Join(dir, ".ldm", "credentials.enc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("clear retained credential")
	}
}

// Browser harness: synthetic auth setup plus the normal authenticated assembly,
// with a private upstream fixture. The product has no test-mode/env-key switch.
func TestIntegrationBrowser(t *testing.T) {
	if os.Getenv("LDM_INTEGRATION_BROWSER") != "1" {
		t.Skip("browser harness")
	}
	name := os.Getenv("LDM_INTEGRATION_SCENARIO")
	if name == "" {
		name = "reference"
	}
	f := fixtureForIntegration(t, name)
	upstream := newIntegrationLinear(t, f, f.Cases[0])
	app := integrationApp(t, filepath.Join(t.TempDir(), ".ldm"), upstream.URL, &memoryKeyring{}, os.Stdout)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := app.run(ctx, []string{"auth", "set"}); err != nil {
		t.Fatal(err)
	}
	if err := app.run(ctx, []string{"serve", "--port", "0", "--no-open"}); err != nil {
		t.Fatal(err)
	}
}
