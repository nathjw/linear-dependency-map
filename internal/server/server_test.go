package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/server"
	"github.com/nathjw/linear-dependency-map/web"
)

func app(t *testing.T, maps contract.MapService) (http.Handler, contract.Preferences) {
	t.Helper()
	f, err := fixtures.Read("reference")
	if err != nil {
		t.Fatal(err)
	}
	s, err := fixtures.NewService("reference")
	if err != nil {
		t.Fatal(err)
	}
	if maps == nil {
		maps = s
	}
	p := contract.Preferences{ContractVersion: contract.Version, Selection: &f.Cases[0].Input.Selection, Review: f.Cases[0].Input.Review}
	prefs, err := server.NewMemoryPreferences(p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := server.New(server.Options{Selectors: s, Maps: maps, Preferences: prefs, Assets: web.Assets()})
	if err != nil {
		t.Fatal(err)
	}
	return h, p
}
func request(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestEmbeddedShellAndEndpoints(t *testing.T) {
	h, p := app(t, nil)
	for _, path := range []string{"/", "/app.js", "/style.css", "/api/v1/identity", "/api/v1/teams", "/api/v1/projects?teamId=team-a", "/api/v1/milestones?projectId=project-a", "/api/v1/preferences"} {
		w := request(h, "GET", path, "", nil)
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if path == "/" && !strings.Contains(w.Body.String(), "Demonstration data only") {
			t.Fatal("missing demonstration label")
		}
	}
	b, _ := json.Marshal(contract.MapRequest{Selection: *p.Selection})
	w := request(h, "POST", "/api/v1/map", string(b), nil)
	var m contract.MapSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || w.Code != 200 || m.Counts.Primary != 26 || len(m.Edges) != 56 {
		t.Fatal(w.Code, w.Body.String(), err)
	}
}
func TestPreferencesRoundTripAndValidation(t *testing.T) {
	h, p := app(t, nil)
	p.Selection.Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2", "m1", "m2"}, IncludeNoMilestone: true}
	p.Review.StateIDsByTeam["team-a"] = []contract.ID{"state-review"}
	b, _ := json.Marshal(p)
	if w := request(h, "PUT", "/api/v1/preferences", string(b), map[string]string{"Origin": "http://127.0.0.1:8787"}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := request(h, "GET", "/api/v1/preferences", "", nil)
	var got contract.Preferences
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Selection.Milestones.IDs) != 2 || got.Selection.Milestones.IDs[0] != "m1" || got.Review.StateIDsByTeam["team-a"][0] != "state-review" {
		t.Fatal(got)
	}
	for _, body := range []string{
		`{"contractVersion":"ldm.v1","selection":null,"review":{"stateIdsByTeam":{}},"apiKey":"SECRET-CANARY"}`,
		`{"contractVersion":"ldm.v1","selection":null,"review":{"stateIdsByTeam":{},"token":"SECRET-CANARY"}}`,
		`{"contractVersion":"future","selection":null,"review":{"stateIdsByTeam":{}}}`,
		`null`, string(b) + ` {}`,
	} {
		w := request(h, "PUT", "/api/v1/preferences", body, nil)
		if w.Code != 400 || strings.Contains(w.Body.String(), "SECRET-CANARY") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	after := request(h, "GET", "/api/v1/preferences", "", nil)
	if after.Body.String() != w.Body.String() {
		t.Fatal("invalid request modified preferences")
	}
}

type failingMap struct{}

func (failingMap) Map(context.Context, contract.MapRequest) (contract.MapSnapshot, error) {
	return contract.MapSnapshot{}, errors.New("upstream Authorization: SECRET-CANARY")
}
func TestHTTPBoundariesAndErrorRedaction(t *testing.T) {
	h, p := app(t, failingMap{})
	b, _ := json.Marshal(contract.MapRequest{Selection: *p.Selection})
	for _, tt := range []struct {
		path, body string
		headers    map[string]string
		code       int
	}{
		{"/api/v1/map", string(b), nil, 503},
		{"/api/v1/map", string(b), map[string]string{"Origin": "https://evil.example"}, 403},
		{"/api/v1/map", string(b), map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"/api/v1/map", string(b), map[string]string{"Content-Type": "text/plain"}, 415},
		{"/api/v1/map", `{"selection":{}}`, nil, 400},
		{"/api/v1/map", strings.Repeat(" ", 65537) + string(b), nil, 400},
		{"/api/v1/absent", "{}", nil, 404},
	} {
		w := request(h, "POST", tt.path, tt.body, tt.headers)
		if w.Code != tt.code || strings.Contains(w.Body.String(), "SECRET-CANARY") || !json.Valid(w.Body.Bytes()) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", "http://evil.example/", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("non-loopback Host accepted")
	}
	h, _ = app(t, nil)
	p.Selection.TeamID = "unrecorded"
	b, _ = json.Marshal(contract.MapRequest{Selection: *p.Selection})
	if w := request(h, "POST", "/api/v1/map", string(b), nil); w.Code != 422 {
		t.Fatal(w.Code)
	}
}
func TestIPv4LoopbackListener(t *testing.T) {
	l, err := server.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	a := l.Addr().(*net.TCPAddr)
	if a.IP.String() != "127.0.0.1" || a.Port == 0 {
		t.Fatal(a)
	}
	if _, err := server.Listen(a.Port); err == nil {
		t.Fatal("occupied port accepted")
	}
	for _, port := range []int{-1, 65536} {
		if _, err := server.Listen(port); err == nil {
			t.Fatal("invalid port accepted")
		}
	}
}
