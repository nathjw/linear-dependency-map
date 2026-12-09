package linear

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueryErrorsRetriesAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		attempts int
		hint     string
		want     error
	}{
		{"http authentication", 401, "lin_api_CANARY", 1, "", ErrRejected},
		{"http permission", 403, "lin_api_CANARY", 1, "", errPermission},
		{"graphql permission", 200, `{"errors":[{"message":"lin_api_CANARY","extensions":{"code":"FORBIDDEN"}}]}`, 1, "", errPermission},
		{"graphql authentication", 200, `{"errors":[{"extensions":{"code":"UNAUTHENTICATED"}}]}`, 1, "", ErrRejected},
		{"graphql error", 200, `{"errors":[{"message":"lin_api_CANARY"}]}`, 1, "", ErrRequest},
		{"permission partial", 200, `{"data":{"value":"safe"},"errors":[{"message":"lin_api_CANARY","extensions":{"code":"FORBIDDEN"}}]}`, 1, "", errPartial},
		{"graphql partial", 200, `{"data":{"value":"safe"},"errors":[{"message":"lin_api_CANARY"}]}`, 1, "", errPartial},
		{"rate http", 429, `{"errors":[{"extensions":{"code":"RATELIMITED"}}]}`, 3, "0", ErrRequest},
		{"rate graphql", 200, `{"errors":[{"extensions":{"code":"RATELIMITED"}}]}`, 3, "0", ErrRequest},
		{"long retry hint", 429, `{}`, 1, "60", ErrRequest},
		{"transient", 503, `lin_api_CANARY`, 3, "0", ErrRequest},
		{"bad request", 400, `lin_api_CANARY`, 1, "", ErrRequest},
		{"malformed", 200, `lin_api_CANARY`, 1, "", ErrRequest},
		{"trailing", 200, `{"data":{}} {}`, 1, "", ErrRequest},
		{"oversized", 200, strings.Repeat("x", maxResponse+1), 1, "", ErrRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts int
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				attempts++
				w.Header().Set("Retry-After", tc.hint)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			var data map[string]any
			err := c.query(context.Background(), "query LDMTest { viewer { id } }", nil, &data)
			if !errors.Is(err, tc.want) || attempts != tc.attempts || strings.Contains(err.Error(), "lin_api_CANARY") {
				t.Fatal(err, attempts)
			}
			if errors.Is(err, errPartial) && data["value"] != "safe" {
				t.Fatal("lost useful partial data")
			}
		})
	}
}
func TestRateLimitRecoversAndHonorsHints(t *testing.T) {
	calls := 0
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0.02")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, identityJSON)
	})
	started := time.Now()
	if _, err := c.Identity(context.Background()); err != nil || calls != 2 || time.Since(started) < 20*time.Millisecond {
		t.Fatal(err, calls)
	}
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header, value string
		want          time.Duration
	}{
		{"Retry-After", "2", 2 * time.Second},
		{"Retry-After", now.Add(3 * time.Second).Format(http.TimeFormat), 3 * time.Second},
		{"X-RateLimit-Requests-Reset", fmt.Sprint(now.Add(4 * time.Second).UnixMilli()), 4 * time.Second},
		{"X-RateLimit-Complexity-Reset", fmt.Sprint(now.Add(7 * time.Second).UnixMilli()), 7 * time.Second},
	} {
		header := http.Header{}
		header.Set(tc.header, tc.value)
		if delay := retryDelay(header, 0, now); delay != tc.want {
			t.Fatal(delay, tc)
		}
	}
}
func TestClientBoundedConcurrencyAndContext(t *testing.T) {
	var active, peak atomic.Int32
	entered := make(chan struct{}, 10)
	release := make(chan struct{})
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		entered <- struct{}{}
		<-release
		fmt.Fprint(w, identityJSON)
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = c.Identity(context.Background()) }()
	}
	for range 4 {
		<-entered
	}
	if peak.Load() != 4 {
		t.Fatal(peak.Load())
	}
	close(release)
	wg.Wait()
	if peak.Load() > 4 {
		t.Fatal("unbounded HTTP concurrency")
	}
}
func TestCancellationDuringHTTPAndRetry(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprint(retry), func(t *testing.T) {
			entered := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(entered)
				if retry {
					w.Header().Set("Retry-After", "5")
					w.WriteHeader(429)
					return
				}
				<-r.Context().Done()
			}))
			defer upstream.Close()
			c, _ := NewClient([]byte("lin_api_CANARY"), ClientOptions{HTTP: upstream.Client(), Endpoint: upstream.URL})
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { _, err := c.Identity(ctx); done <- err }()
			<-entered
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("cancellation delayed")
			}
		})
	}
}
func TestOperationTimeoutAndRedirect(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body); <-r.Context().Done() }))
		defer upstream.Close()
		c, _ := NewClient([]byte("lin_api_CANARY"), ClientOptions{HTTP: upstream.Client(), Endpoint: upstream.URL, OperationTimeout: 20 * time.Millisecond})
		if _, err := c.Identity(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	t.Run("redirect", func(t *testing.T) {
		reached := false
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/target" {
				reached = true
				fmt.Fprint(w, identityJSON)
				return
			}
			http.Redirect(w, r, "/target", 307)
		}))
		defer upstream.Close()
		c, _ := NewClient([]byte("lin_api_CANARY"), ClientOptions{HTTP: upstream.Client(), Endpoint: upstream.URL})
		if _, err := c.Identity(context.Background()); err == nil || reached {
			t.Fatal("credential redirect followed", err)
		}
	})
}
func TestPaginationAuthFailureStopsBeforeNestedQueries(t *testing.T) {
	calls := 0
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		calls++
		if r.Variables["after"] != nil {
			w.WriteHeader(401)
			return
		}
		if !strings.Contains(r.Query, "LDMProjects(") {
			t.Error("continued after credential failure")
		}
		respond(w, map[string]any{"team": map[string]any{"projects": connectionJSON([]any{map[string]any{"id": "p", "name": "Project"}}, "next")}})
	})
	if _, err := c.Projects(context.Background(), "team"); !errors.Is(err, ErrRejected) || calls != 2 {
		t.Fatal(err, calls)
	}
}
