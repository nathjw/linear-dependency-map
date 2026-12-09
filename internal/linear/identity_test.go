package linear

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const identityJSON = `{"data":{"viewer":{"id":"user-1","name":"Test User"},"organization":{"id":"workspace-1","name":"Test Workspace"}}}`

func TestIdentityUsesPersonalKeyAndSmallReadOnlyQuery(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "lin_api_test_secret" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != identityQuery || strings.Contains(string(body), "lin_api_test_secret") {
			t.Error("unexpected query")
		}
		fmt.Fprint(w, identityJSON)
	}))
	defer fake.Close()
	client := &IdentityClient{HTTP: fake.Client(), Endpoint: fake.URL}
	got, err := client.Validate(context.Background(), []byte("lin_api_test_secret"))
	if err != nil || got.User.ID != "user-1" || got.Workspace.ID != "workspace-1" {
		t.Fatalf("identity: %v", err)
	}
}
func TestIdentityFailuresAreSafe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unauthorized", 401, "lin_api_test_secret", ErrRejected},
		{"forbidden", 403, "lin_api_test_secret", ErrRejected},
		{"rate limited", 429, "lin_api_test_secret", ErrIdentity},
		{"server failure", 500, "lin_api_test_secret", ErrIdentity},
		{"graphql error", 200, `{"errors":[{"message":"lin_api_test_secret"}]}`, ErrRejected},
		{"partial graphql", 200, strings.TrimSuffix(identityJSON, "}") + `,"errors":[{"message":"lin_api_test_secret"}]}`, ErrRejected},
		{"missing identity", 200, `{"data":{}}`, ErrIdentity},
		{"malformed", 200, "lin_api_test_secret", ErrIdentity},
		{"oversized", 200, strings.Repeat("x", 65537), ErrIdentity},
		{"trailing", 200, identityJSON + `{}`, ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer fake.Close()
			client := &IdentityClient{HTTP: fake.Client(), Endpoint: fake.URL}
			_, err := client.Validate(context.Background(), []byte("lin_api_test_secret"))
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "lin_api_test_secret") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
func TestIdentityDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	var reached atomic.Bool
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			reached.Store(true)
			fmt.Fprint(w, identityJSON)
			return
		}
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	}))
	defer fake.Close()
	client := &IdentityClient{HTTP: fake.Client(), Endpoint: fake.URL}
	if _, err := client.Validate(context.Background(), []byte("secret")); !errors.Is(err, ErrIdentity) {
		t.Fatal(err)
	}
	if reached.Load() {
		t.Fatal("followed credential-bearing redirect")
	}
}
func TestIdentityCancellationAndTimeout(t *testing.T) {
	entered := make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
	}))
	defer fake.Close()
	client := &IdentityClient{HTTP: fake.Client(), Endpoint: fake.URL}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := client.Validate(ctx, []byte("secret")); done <- err }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	client = &IdentityClient{HTTP: &http.Client{Timeout: time.Millisecond}, Endpoint: "http://127.0.0.1:1"}
	if _, err := client.Validate(context.Background(), []byte("secret")); !errors.Is(err, ErrIdentity) {
		t.Fatal(err)
	}
}
