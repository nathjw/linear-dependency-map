package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
)

// Informational and invalid commands must work without any application services.
func commandTestApp(t *testing.T, out io.Writer) application {
	t.Helper()
	unexpected := func() error {
		t.Error("command accessed application services")
		return errors.New("unexpected application access")
	}
	return application{
		out:         out,
		store:       func() (credentials.Store, error) { return nil, unexpected() },
		preferences: func() (contract.PreferenceStore, error) { return nil, unexpected() },
		prompt:      func(context.Context) ([]byte, error) { return nil, unexpected() },
		open:        func(context.Context, string) error { return unexpected() },
	}
}

func TestCommandHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"Usage:", "auth", "serve", "completion", "Examples:"}},
		{[]string{"-h"}, []string{"ldm auth set", "ldm serve --fixture reference"}},
		{[]string{"--help"}, []string{"Explore a read-only map", "Examples:"}},
		{[]string{"help"}, []string{"Usage:", "ldm serve"}},
		{[]string{"auth"}, []string{"set", "clear", "hidden terminal prompt", "Restart"}},
		{[]string{"auth", "--help"}, []string{"ldm auth [command]", "never as arguments"}},
		{[]string{"auth", "set", "-h"}, []string{"ldm auth set", "Read permission", "existing credential"}},
		{[]string{"help", "auth", "clear"}, []string{"ldm auth clear", "does not revoke", "Restart"}},
		{[]string{"serve", "--help"}, []string{"-p, --port int", "default 8787", "--no-open", "--fixture", "Ctrl-C", "name defaults to showcase", strings.Join(fixtures.Names(), ", ")}},
		{[]string{"help", "serve"}, []string{"ldm serve --port 0 --no-open", "Available fixtures:"}},
		{[]string{"completion"}, []string{"bash", "zsh", "fish", "powershell"}},
		{[]string{"completion", "bash", "--help"}, []string{"source <(ldm completion bash)"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var output bytes.Buffer
			if err := commandTestApp(t, &output).run(context.Background(), tc.args); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(output.String(), want) {
					t.Fatalf("help missing %q:\n%s", want, &output)
				}
			}
		})
	}
}

func TestCommandErrorsAreActionableAndRedacted(t *testing.T) {
	const secret = "lin_api_ARGUMENT_SECRET"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{secret}, "unknown command"},
		{[]string{"sevre"}, "did you mean serve?"},
		{[]string{"--" + secret}, "unknown or malformed option"},
		{[]string{"help", secret}, "unknown help topic"},
		{[]string{"help", "serve", secret}, "unknown help topic"},
		{[]string{"auth", secret}, "never as arguments"},
		{[]string{"auth", "set", secret}, "never as arguments"},
		{[]string{"auth", "clear", "--", secret}, "never as arguments"},
		{[]string{"serve", "--port", secret}, "--port must be a whole number"},
		{[]string{"serve", "-p", secret}, "--port must be a whole number"},
		{[]string{"serve", "--port"}, "--port requires a value"},
		{[]string{"serve", "--port=-1"}, "--port must be between"},
		{[]string{"serve", "--port=65536"}, "--port must be between"},
		{[]string{"serve", "--no-open=" + secret}, "--no-open requires a valid bool"},
		{[]string{"serve", "--help=" + secret}, "--help requires a valid bool"},
		{[]string{"serve", "--fixture", secret}, "--fixture must be one of:"},
		{[]string{"serve", "--fixture="}, "--fixture must be one of:"},
		{[]string{"serve", "--credential=" + secret}, "unknown or malformed option"},
		{[]string{"serve", secret, "--no-open"}, "does not accept positional arguments"},
		{[]string{"completion", secret}, "unknown command"},
		{[]string{"completion", "bash", secret}, "does not accept positional arguments"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var output bytes.Buffer
			err := commandTestApp(t, &output).run(context.Background(), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "--help") {
				t.Fatalf("wanted %q and help guidance; got %v", tc.want, err)
			}
			if strings.Contains(err.Error()+output.String(), secret) || output.Len() != 0 {
				t.Fatalf("invalid command printed arguments or extra output: %v, %s", err, &output)
			}
		})
	}
}

func TestShellCompletion(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			var output bytes.Buffer
			if err := commandTestApp(t, &output).run(context.Background(), []string{"completion", shell}); err != nil {
				t.Fatal(err)
			}
			if output.Len() < 100 || !strings.Contains(output.String(), "ldm") || strings.Contains(output.String(), "Usage:") {
				t.Fatalf("missing completion script: %s", &output)
			}
		})
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"__completeNoDesc", "serve", "--fixture", "ref"}, strings.Join(fixtures.Names(), "\n") + "\n:4\n"},
		{[]string{"__completeNoDesc", "serve", "--fixture=ref"}, strings.Join(fixtures.Names(), "\n") + "\n:4\n"},
		{[]string{"__completeNoDesc", "serve", "--port", ""}, ":4\n"},
		{[]string{"__completeNoDesc", "serve", "-p", ""}, ":4\n"},
		{[]string{"__completeNoDesc", "serve", "--no-open", "--fixture", ""}, strings.Join(fixtures.Names(), "\n") + "\n:4\n"},
		{[]string{"__completeNoDesc", "auth", "set", ""}, ":4\n"},
		{[]string{"__completeNoDesc", "help", "auth", "s"}, "set\n:4\n"},
		{[]string{"__completeNoDesc", "auth", "s"}, "set\n:4\n"},
		{[]string{"__completeNoDesc", "serve", "--no"}, "--no-open\n:4\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var output bytes.Buffer
			if err := commandTestApp(t, &output).run(context.Background(), tc.args); err != nil {
				t.Fatal(err)
			}
			if output.String() != tc.want {
				t.Fatalf("completion %q, want %q", output.String(), tc.want)
			}
		})
	}
}

// Run in a child to capture Cobra's completion diagnostics, which may write
// directly to os.Stderr rather than the command's configured writer.
func TestCompletionRedactionProcess(t *testing.T) {
	if os.Getenv("LDM_TEST_COMPLETION") == "1" {
		for i, arg := range os.Args {
			if arg == "--" {
				if err := commandTestApp(t, os.Stdout).run(context.Background(), os.Args[i+1:]); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("missing completion arguments")
	}
	const secret = "lin_api_COMPLETION_SECRET"
	for _, args := range [][]string{
		{"__complete"},
		{"__complete", secret, ""},
		{"__complete", "serve", "--port", secret, ""},
		{"__complete", "serve", "--" + secret, ""},
		{"__completeNoDesc", "serve", "--" + secret + "=x"},
		{"__complete", "auth", "set", secret, ""},
		{"__complete", "completion", "bash", secret, ""},
		{"__complete", "serve", "--fixture", secret, "--port", "--no"},
		{"__complete", "serve", "--fixture", "--" + secret, ""},
		{"__complete", "serve", "--fixture", secret, "--fixture", "--port", ""},
		{"--help=false", "__complete", "serve", "--port", secret, ""},
	} {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCompletionRedactionProcess$", "--"}, args...)...)
		debugPath := filepath.Join(t.TempDir(), "completion.log")
		cmd.Env = append(os.Environ(), "LDM_TEST_COMPLETION=1", "BASH_COMP_DEBUG_FILE="+debugPath)
		output, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(output), secret) || !strings.Contains(string(output), ":5\n") {
			t.Errorf("completion %q: %v, output %q", args, err, output)
		}
		debug, err := os.ReadFile(debugPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if bytes.Contains(debug, []byte(secret)) {
			t.Errorf("completion %q leaked a secret to the debug log", args)
		}
	}
}

func TestServeShortPortAndCancellation(t *testing.T) {
	output := &capture{urls: make(chan string, 1)}
	app := commandTestApp(t, output)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.run(ctx, []string{"serve", "--fixture=reference", "-p0", "--no-open"}) }()
	select {
	case url := <-output.urls:
		if !strings.HasPrefix(url, "http://127.0.0.1:") {
			t.Fatalf("unexpected address %q", url)
		}
	case err := <-done:
		t.Fatalf("startup failed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timed out")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

func TestServeDefaultFixture(t *testing.T) {
	for _, args := range [][]string{
		{"serve", "--fixture", "-p0", "--no-open"},
		{"serve", "-p0", "--no-open", "--fixture"},
		{"serve", "--fixture", "showcase", "-p0", "--no-open"},
		{"serve", "--fixture=showcase", "-p0", "--no-open"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			output := &capture{urls: make(chan string, 1)}
			app := commandTestApp(t, output)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- app.run(ctx, args) }()
			select {
			case url := <-output.urls:
				client := &http.Client{Timeout: 2 * time.Second}
				response, err := client.Get(url + "/api/v1/demo")
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				var demo struct {
					Name string `json:"name"`
				}
				if err := json.NewDecoder(response.Body).Decode(&demo); err != nil {
					t.Fatal(err)
				}
				if response.StatusCode != http.StatusOK || demo.Name != "showcase" {
					t.Fatalf("wrong default fixture: %+v", demo)
				}
			case err := <-done:
				t.Fatalf("startup failed: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("startup timed out")
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("shutdown timed out")
			}
		})
	}
}
