// Package server owns the local HTTP boundary (Lane 1). Services are injected;
// browser implementations never need to change handlers to persist preferences.
package server

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/linear"
)

type Options struct {
	Selectors   contract.Selectors
	Maps        contract.MapService
	Preferences contract.PreferenceStore
	Assets      fs.FS
	// Demo is optional fixture-only metadata for the fixed preview. Never set in
	// live mode. Its shape is documented separately from the stable product API.
	Demo any
}

// Listen has no host argument: all callers, including future CLI assembly,
// bind explicitly to IPv4 loopback. Port 0 is useful for tests/development.
func Listen(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, errors.New("invalid port")
	}
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func New(o Options) (http.Handler, error) {
	if o.Selectors == nil || o.Maps == nil || o.Preferences == nil || o.Assets == nil {
		return nil, errors.New("server services are required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/identity", func(w http.ResponseWriter, r *http.Request) {
		v, e := o.Selectors.Identity(r.Context())
		result(w, v, e)
	})
	mux.HandleFunc("GET /api/v1/teams", func(w http.ResponseWriter, r *http.Request) { v, e := o.Selectors.Teams(r.Context()); result(w, v, e) })
	mux.HandleFunc("GET /api/v1/projects", func(w http.ResponseWriter, r *http.Request) {
		id := contract.ID(r.URL.Query().Get("teamId"))
		if !contract.ValidID(id) {
			fail(w, 400, "invalid_selection", "A teamId is required.")
			return
		}
		v, e := o.Selectors.Projects(r.Context(), id)
		result(w, v, e)
	})
	mux.HandleFunc("GET /api/v1/milestones", func(w http.ResponseWriter, r *http.Request) {
		id := contract.ID(r.URL.Query().Get("projectId"))
		if !contract.ValidID(id) {
			fail(w, 400, "invalid_selection", "A projectId is required.")
			return
		}
		v, e := o.Selectors.Milestones(r.Context(), id)
		result(w, v, e)
	})
	mux.HandleFunc("POST /api/v1/map", func(w http.ResponseWriter, r *http.Request) {
		var req contract.MapRequest
		if !decode(w, r, &req) {
			return
		}
		s, err := contract.CanonicalSelection(req.Selection)
		if err != nil {
			fail(w, 400, "invalid_selection", "Choose a team, project and milestone scope.")
			return
		}
		req.Selection = s
		v, e := o.Maps.Map(r.Context(), req)
		result(w, v, e)
	})
	mux.HandleFunc("GET /api/v1/preferences", func(w http.ResponseWriter, r *http.Request) { v, e := o.Preferences.Load(r.Context()); result(w, v, e) })
	mux.HandleFunc("PUT /api/v1/preferences", func(w http.ResponseWriter, r *http.Request) {
		var p contract.Preferences
		if !decode(w, r, &p) {
			return
		}
		if err := contract.ValidatePreferences(p); err != nil {
			fail(w, 400, "invalid_preferences", "Preferences must match ldm.v1.")
			return
		}
		if p.Selection != nil {
			s, _ := contract.CanonicalSelection(*p.Selection)
			p.Selection = &s
		}
		if err := o.Preferences.Save(r.Context(), p); err != nil {
			result(w, nil, err)
			return
		}
		writeJSON(w, 200, p)
	})
	if o.Demo != nil {
		mux.HandleFunc("GET /api/v1/demo", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, o.Demo) })
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "not_found", "Unknown endpoint or method.") })
	assets := http.FileServer(http.FS(o.Assets))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, 405, "method_not_allowed", "Use GET for embedded assets.")
			return
		}
		assets.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		host := r.Host
		if h, _, e := net.SplitHostPort(host); e == nil {
			host = h
		}
		if host != "127.0.0.1" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fail(w, 403, "forbidden_origin", "Use the local application URL.")
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, 415, "invalid_content_type", "Use application/json.")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, 400, "invalid_json", "Request body does not match the contract.")
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		fail(w, 400, "invalid_json", "Expected one JSON object.")
		return false
	}
	return true
}
func result(w http.ResponseWriter, value any, err error) {
	if errors.Is(err, linear.ErrSelection) {
		fail(w, 400, "invalid_selection", "The selected team, project or milestone is unavailable.")
		return
	}
	if errors.Is(err, contract.ErrFixtureSelection) {
		fail(w, 422, "fixture_selection_unavailable", "This fixture has no recorded output for that selection.")
		return
	}
	if err != nil {
		fail(w, 503, "service_unavailable", "Unable to load application data.")
		return
	}
	writeJSON(w, 200, value)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, contract.ErrorResponse{ContractVersion: contract.Version, Error: contract.APIError{Code: code, Message: message}})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	b, err := json.Marshal(value)
	if err != nil {
		status = 500
		b = []byte(`{"contractVersion":"ldm.v1","error":{"code":"encoding_failed","message":"Unable to encode response."}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.Copy(w, strings.NewReader(string(b)+"\n"))
}
