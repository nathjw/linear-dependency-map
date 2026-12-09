package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type startupOutput struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	url    chan string
}

func (o *startupOutput) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, err := o.buffer.Write(b)
	if strings.HasPrefix(string(b), "http://") {
		o.url <- strings.TrimSpace(string(b))
	}
	return n, err
}
func (o *startupOutput) String() string { o.mu.Lock(); defer o.mu.Unlock(); return o.buffer.String() }

func TestRunLoopbackCustomPortBrowserAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		noOpen, fail, custom bool
	}{{"opens", false, false, false}, {"no open", true, false, false}, {"browser failure", false, true, false}, {"custom port", false, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			port := 0
			if tc.custom {
				l, err := Listen(0)
				if err != nil {
					t.Fatal(err)
				}
				port = l.Addr().(*net.TCPAddr).Port
				_ = l.Close()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			output := &startupOutput{url: make(chan string, 1)}
			opened := make(chan string, 1)
			opener := func(ctx context.Context, url string) error {
				opened <- url
				if tc.fail {
					return errors.New("browser error containing private data")
				}
				return nil
			}
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ready") }), RunOptions{Port: port, NoOpen: tc.noOpen, OpenBrowser: opener, Output: output})
			}()
			var url string
			select {
			case url = <-output.url:
			case err := <-done:
				t.Fatalf("startup failed: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("no URL")
			}
			host, rawPort, err := net.SplitHostPort(strings.TrimPrefix(url, "http://"))
			if err != nil || host != "127.0.0.1" {
				t.Fatal("not explicit IPv4 loopback")
			}
			if tc.custom && rawPort != strconv.Itoa(port) {
				t.Fatal("custom port ignored")
			}
			response, err := (&http.Client{Timeout: time.Second}).Get(url)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if string(body) != "ready" {
				t.Fatal("server not ready")
			}
			if !tc.noOpen {
				select {
				case got := <-opened:
					if got != url {
						t.Fatal("wrong browser URL")
					}
				case <-time.After(time.Second):
					t.Fatal("browser not opened")
				}
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("shutdown stuck")
			}
			select {
			case <-opened:
				t.Fatal("unexpected browser open")
			default:
			}
			if tc.fail && !strings.Contains(output.String(), "open the printed URL manually") {
				t.Fatal("missing browser fallback")
			}
			if strings.Contains(output.String(), "private data") {
				t.Fatal("raw browser error exposed")
			}
			l, err := net.Listen("tcp4", strings.TrimPrefix(url, "http://"))
			if err != nil {
				t.Fatalf("listener not released: %v", err)
			}
			l.Close()
		})
	}
}
func TestRunOccupiedInvalidPortAndCancelledStartup(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var output bytes.Buffer
	for _, port := range []int{l.Addr().(*net.TCPAddr).Port, -1, 65536} {
		err := Run(context.Background(), http.NotFoundHandler(), RunOptions{Port: port, NoOpen: true, Output: &output})
		if err == nil || !strings.Contains(err.Error(), "127.0.0.1:") {
			t.Fatalf("port failure: %v", err)
		}
		if output.Len() != 0 {
			t.Fatal("announced a URL after failed bind")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, http.NotFoundHandler(), RunOptions{NoOpen: true, Output: &output}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestCancellationReachesRequestsAndBrowser(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	output := &startupOutput{url: make(chan string, 1)}
	browserDone := make(chan struct{})
	opener := func(ctx context.Context, _ string) error { <-ctx.Done(); close(browserDone); return ctx.Err() }
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done() })
	done := make(chan error, 1)
	go func() { done <- Run(ctx, handler, RunOptions{OpenBrowser: opener, Output: output}) }()
	url := <-output.url
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		r, err := (&http.Client{Timeout: 2 * time.Second}).Get(url)
		if err == nil {
			r.Body.Close()
		}
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown stuck")
	}
	<-browserDone
	<-requestDone
}

type failedOutput struct{}

func (failedOutput) Write([]byte) (int, error) { return 0, errors.New("output failed") }
func TestStartupOutputFailureClosesListener(t *testing.T) {
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	err = Run(context.Background(), http.NotFoundHandler(), RunOptions{Port: port, NoOpen: true, Output: failedOutput{}})
	if err == nil {
		t.Fatal("ignored startup output failure")
	}
	l, err = Listen(port)
	if err != nil {
		t.Fatal("startup failure leaked listener")
	}
	l.Close()
}
