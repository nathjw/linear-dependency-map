package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
)

var (
	ErrRequest = errors.New("unable to load Linear data")
	// ErrUnavailable marks transport/rate-limit/server outages without including
	// upstream request or response details. Other failures do not authorize
	// using a previously verified identity.
	ErrUnavailable = fmt.Errorf("%w: temporarily unavailable", ErrRequest)
	ErrSelection   = errors.New("selection is not accessible or no longer belongs to the selected scope")
	errPartial     = errors.New("Linear returned incomplete data")
	errPermission  = errors.New("Linear resource is not readable")
)

// Client owns one immutable credential for the lifetime of a server. Construct a
// new client/cache after auth changes. Options are Go-only injection, never HTTP
// preferences, environment variables, or CLI credential arguments.
type Client struct {
	key      string
	endpoint string
	http     *http.Client
	slots    chan struct{}
	timeout  time.Duration
}
type ClientOptions struct {
	HTTP     *http.Client
	Endpoint string
	// OperationTimeout bounds an entire paginated operation, including retries.
	OperationTimeout time.Duration
}

func NewClient(key []byte, options ClientOptions) (*Client, error) {
	if !credentials.ValidAPIKey(key) {
		return nil, ErrRejected
	}
	h := http.Client{Timeout: 15 * time.Second}
	if options.HTTP != nil {
		h = *options.HTTP
	}
	if h.Timeout <= 0 || h.Timeout > 15*time.Second {
		h.Timeout = 15 * time.Second
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := options.Endpoint
	if endpoint == "" {
		endpoint = Endpoint
	}
	timeout := options.OperationTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	return &Client{key: string(key), endpoint: endpoint, http: &h, slots: make(chan struct{}, 4), timeout: timeout}, nil
}

const pageSize = 50
const maxPages = 1000
const maxResponse = 4 << 20
const pageFields = `pageInfo { hasNextPage endCursor }`

type pageInfo struct {
	HasNextPage *bool   `json:"hasNextPage"`
	EndCursor   *string `json:"endCursor"`
}
type connection[T any] struct {
	Nodes    []T       `json:"nodes"`
	PageInfo *pageInfo `json:"pageInfo"`
}

// query never returns upstream text, HTTP bodies, URLs or request material in
// errors. GraphQL data plus errors remains available to the partial-data loader.
func (c *Client) query(ctx context.Context, query string, variables map[string]any, out any) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	body, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{query, variables})
	if err != nil || len(body) > 128<<10 {
		return ErrRequest
	}
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			return ErrRequest
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", c.key)
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrUnavailable
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		resp.Body.Close()
		if resp.StatusCode == 401 {
			return ErrRejected
		}
		if resp.StatusCode == 403 {
			return errPermission
		}
		var envelope struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Extensions struct {
					Code string `json:"code"`
				} `json:"extensions"`
			} `json:"errors"`
		}
		valid := readErr == nil && len(data) <= maxResponse && json.Unmarshal(data, &envelope) == nil
		rate := resp.StatusCode == 429
		permission := false
		if valid {
			for _, e := range envelope.Errors {
				switch strings.ToUpper(e.Extensions.Code) {
				case "UNAUTHENTICATED", "AUTHENTICATION_ERROR":
					return ErrRejected
				case "FORBIDDEN", "PERMISSION_DENIED":
					permission = true
				case "RATELIMITED", "RATE_LIMITED":
					rate = true
				}
			}
		}
		if permission && (len(envelope.Data) == 0 || string(envelope.Data) == "null") {
			return errPermission
		}
		retry := !permission && (rate || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504)
		if retry && attempt < 2 {
			delay := retryDelay(resp.Header, attempt, time.Now())
			// Do not retry earlier than an upstream hint. Long waits end this attempt;
			// the user can refresh later, without tying up a local request indefinitely.
			if delay > 5*time.Second {
				return ErrUnavailable
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		if (!permission && rate) || (resp.StatusCode >= 500 && resp.StatusCode <= 599) {
			return ErrUnavailable
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrUnavailable
		}
		if resp.StatusCode != 200 || !valid {
			return ErrRequest
		}
		if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
			return ErrRequest
		}
		if json.Unmarshal(envelope.Data, out) != nil {
			return ErrRequest
		}
		if len(envelope.Errors) > 0 {
			return errPartial
		}
		return nil
	}
	return ErrRequest
}
func retryDelay(headers http.Header, attempt int, now time.Time) time.Duration {
	delay := time.Duration(1<<attempt) * 200 * time.Millisecond
	if raw := headers.Get("Retry-After"); raw != "" {
		if seconds, err := strconv.ParseFloat(raw, 64); err == nil && seconds >= 0 {
			if seconds > 5 {
				return 6 * time.Second
			}
			return time.Duration(seconds * float64(time.Second))
		}
		if when, err := http.ParseTime(raw); err == nil {
			return max(0, when.Sub(now))
		}
	}
	for _, name := range []string{"X-RateLimit-Requests-Reset", "X-RateLimit-Endpoint-Requests-Reset", "X-RateLimit-Complexity-Reset"} {
		if ms, err := strconv.ParseInt(headers.Get(name), 10, 64); err == nil {
			delay = max(delay, time.UnixMilli(ms).Sub(now))
		}
	}
	return delay
}

// pages supports a single bounded connection per query. Nested connections are
// paged independently, so outer completion never implies nested completion.
func pages[T any](ctx context.Context, c *Client, query string, vars map[string]any, path ...string) ([]T, bool, error) {
	return connectionPages[T](ctx, c, query, vars, nil, path...)
}

// Reuse an embedded first page; every nested cursor is still followed independently.
func connectionPages[T any](ctx context.Context, c *Client, query string, vars map[string]any, first *connection[T], path ...string) ([]T, bool, error) {
	nodes := []T{}
	seen := map[string]bool{}
	varsCopy := map[string]any{"first": pageSize, "after": nil}
	for k, v := range vars {
		varsCopy[k] = v
	}
	for n := 0; n < maxPages; n++ {
		if err := ctx.Err(); err != nil {
			return nodes, false, err
		}
		var page connection[T]
		var err error
		if n == 0 && first != nil {
			page = *first
		} else {
			var data json.RawMessage
			err = c.query(ctx, query, varsCopy, &data)
			if err != nil && !errors.Is(err, errPartial) {
				return nodes, false, err
			}
			for _, key := range path {
				var obj map[string]json.RawMessage
				if json.Unmarshal(data, &obj) != nil {
					return nodes, false, errPartial
				}
				data = obj[key]
			}
			if json.Unmarshal(data, &page) != nil {
				return nodes, false, errPartial
			}
		}
		if page.Nodes == nil {
			return nodes, false, errPartial
		}
		nodes = append(nodes, page.Nodes...)
		if err != nil || page.PageInfo == nil || page.PageInfo.HasNextPage == nil {
			return nodes, false, errPartial
		}
		if !*page.PageInfo.HasNextPage {
			return nodes, true, nil
		}
		cursor := page.PageInfo.EndCursor
		if cursor == nil || *cursor == "" || seen[*cursor] {
			return nodes, false, errPartial
		}
		seen[*cursor] = true
		varsCopy["after"] = *cursor
	}
	return nodes, false, errPartial
}
func metadata(complete bool) contract.Metadata {
	return contract.Metadata{ContractVersion: contract.Version, Source: contract.SourceLinear, FetchedAt: time.Now().UTC(), Completeness: contract.Completeness{Issues: complete, Relations: complete, Endpoints: complete}, Warnings: []contract.Warning{}}
}
func finishMeta(m *contract.Metadata) {
	if m.Completeness.Complete() {
		t := m.FetchedAt
		m.LastSuccessfulAt = &t
	}
}
func warning(code, message string, ids ...contract.ID) contract.Warning {
	if ids == nil {
		ids = []contract.ID{}
	}
	return contract.Warning{Code: code, Message: message, IssueIDs: ids}
}

var _ contract.Loader = (*Client)(nil)
