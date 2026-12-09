package credentials

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

const keyringHelperArgument = "--internal-keyring-helper-v1"

// OSKeyring isolates the non-cancellable platform provider in a child process.
// Run waits for that process to exit, including on cancellation, before returning
// to FileStore. No provider goroutine can resume a mutation after its lock is
// released. The command seam is private and used only by deterministic tests.
type OSKeyring struct {
	command func(context.Context) (*exec.Cmd, error)
}

type keyringRequest struct {
	Operation string `json:"operation"`
	Service   string `json:"service"`
	Account   string `json:"account"`
	Key       []byte `json:"key,omitempty"`
}
type keyringResponse struct {
	Key   []byte `json:"key,omitempty"`
	Error string `json:"error,omitempty"`
}

func (o OSKeyring) Get(ctx context.Context, service, account string) ([]byte, error) {
	response, err := o.call(ctx, keyringRequest{Operation: "get", Service: service, Account: account})
	if err != nil {
		return nil, err
	}
	if len(response.Key) != 32 {
		clear(response.Key)
		return nil, ErrCorrupt
	}
	return response.Key, nil
}
func (o OSKeyring) Set(ctx context.Context, service, account string, key []byte) error {
	if len(key) != 32 {
		return ErrCorrupt
	}
	_, err := o.call(ctx, keyringRequest{Operation: "set", Service: service, Account: account, Key: key})
	return err
}
func (o OSKeyring) Delete(ctx context.Context, service, account string) error {
	_, err := o.call(ctx, keyringRequest{Operation: "delete", Service: service, Account: account})
	return err
}

func (o OSKeyring) call(ctx context.Context, request keyringRequest) (keyringResponse, error) {
	var response keyringResponse
	if err := ctx.Err(); err != nil {
		return response, err
	}
	factory := o.command
	if factory == nil {
		factory = func(ctx context.Context) (*exec.Cmd, error) {
			executable, err := os.Executable()
			if err != nil {
				return nil, err
			}
			return exec.CommandContext(ctx, executable, keyringHelperArgument), nil
		}
	}
	command, err := factory(ctx)
	if err != nil {
		return response, ErrKeyUnavailable
	}
	configureKeyringCommand(command)
	encoded, err := json.Marshal(request)
	if err != nil {
		return response, ErrKeyUnavailable
	}
	defer clear(encoded)
	var output bytes.Buffer
	defer func() { clear(output.Bytes()) }()
	// Secrets go only through private pipes, never arguments, environment, files,
	// or provider diagnostics. Run joins the pipe copiers as well as the process.
	command.Stdin = bytes.NewReader(encoded)
	command.Stdout = &output
	command.Stderr = io.Discard
	command.WaitDelay = time.Second
	err = runKeyringCommand(command)
	if ctx.Err() != nil {
		return response, ctx.Err()
	}
	if err != nil || json.Unmarshal(output.Bytes(), &response) != nil {
		return keyringResponse{}, ErrKeyUnavailable
	}
	switch response.Error {
	case "":
		return response, nil
	case "missing":
		return keyringResponse{}, ErrKeyMissing
	case "locked":
		return keyringResponse{}, ErrKeyLocked
	case "corrupt":
		return keyringResponse{}, ErrCorrupt
	default:
		return keyringResponse{}, ErrKeyUnavailable
	}
}

// RunKeyringHelper is an internal re-exec entry point, called by main before
// installing signal handlers. A helper handles exactly one bounded pipe request.
// It is not a user command or a credential-input fallback.
func RunKeyringHelper(args []string, in io.Reader, out io.Writer) bool {
	if len(args) != 1 || args[0] != keyringHelperArgument {
		return false
	}
	runKeyringHelper(in, out, nativeKeyringRequest)
	return true
}

func runKeyringHelper(in io.Reader, out io.Writer, provider func(keyringRequest) keyringResponse) {
	response := keyringResponse{Error: "unavailable"}
	encoded, err := io.ReadAll(io.LimitReader(in, 8193))
	defer clear(encoded)
	var request keyringRequest
	if err == nil && len(encoded) <= 8192 && json.Unmarshal(encoded, &request) == nil {
		defer clear(request.Key)
		if request.Service != "" && request.Account != "" {
			response = provider(request)
		}
	}
	defer clear(response.Key)
	_ = json.NewEncoder(out).Encode(response)
}

func nativeKeyringRequest(request keyringRequest) keyringResponse {
	var response keyringResponse
	var err error
	switch request.Operation {
	case "get":
		var value string
		value, err = keyring.Get(request.Service, request.Account)
		if err == nil {
			response.Key, err = base64.StdEncoding.DecodeString(value)
			if err != nil || len(response.Key) != 32 {
				clear(response.Key)
				return keyringResponse{Error: "corrupt"}
			}
		}
	case "set":
		if len(request.Key) != 32 {
			return keyringResponse{Error: "corrupt"}
		}
		err = keyring.Set(request.Service, request.Account, base64.StdEncoding.EncodeToString(request.Key))
	case "delete":
		err = keyring.Delete(request.Service, request.Account)
	default:
		return keyringResponse{Error: "unavailable"}
	}
	switch providerError(err) {
	case nil:
		return response
	case ErrKeyMissing:
		return keyringResponse{Error: "missing"}
	case ErrKeyLocked:
		return keyringResponse{Error: "locked"}
	default:
		return keyringResponse{Error: "unavailable"}
	}
}

func providerError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrKeyMissing
	}
	// Providers lack a common locked/denied sentinel. Classify known messages
	// without ever returning their text. Unknown errors remain unavailable.
	message := strings.ToLower(err.Error())
	for _, hint := range []string{"locked", "failed to unlock", "denied", "dismissed", "interaction is not allowed", "canceled", "cancelled"} {
		if strings.Contains(message, hint) {
			return ErrKeyLocked
		}
	}
	return ErrKeyUnavailable
}
func safeKeyringError(err error) error {
	for _, safe := range []error{context.Canceled, context.DeadlineExceeded, ErrKeyMissing, ErrKeyLocked, ErrKeyUnavailable, ErrCorrupt} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return ErrKeyUnavailable
}
