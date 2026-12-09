package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/credentials"
)

const Endpoint = "https://api.linear.app/graphql"
const identityQuery = `{"query":"query LDMIdentity { viewer { id name } organization { id name } }"}`

var (
	ErrRejected = errors.New("Linear rejected the API key; check its validity and read permissions, then run ldm auth set")
	ErrIdentity = errors.New("unable to validate Linear identity; check connectivity and try again")
)

// IdentityClient deliberately implements only A1 validation. A2 owns the loader.
// Endpoint and HTTP are injectable for tests, never CLI/environment overrides.
type IdentityClient struct {
	HTTP     *http.Client
	Endpoint string
}

func NewIdentityClient() *IdentityClient {
	return &IdentityClient{HTTP: &http.Client{Timeout: 15 * time.Second}, Endpoint: Endpoint}
}

func (c *IdentityClient) Validate(ctx context.Context, key []byte) (contract.Identity, error) {
	var empty contract.Identity
	if !credentials.ValidAPIKey(key) {
		return empty, ErrRejected
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewBufferString(identityQuery))
	if err != nil || c.HTTP == nil {
		return empty, ErrIdentity
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", string(key)) // Personal keys have no Bearer prefix.
	client := *c.HTTP
	// Never follow redirects with a credential, including same-host redirects.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if client.Timeout == 0 {
		client.Timeout = 15 * time.Second
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, ErrIdentity
	}
	defer response.Body.Close()
	if response.StatusCode == 401 || response.StatusCode == 403 {
		return empty, ErrRejected
	}
	if response.StatusCode != 200 {
		return empty, ErrIdentity
	}
	var result struct {
		Data struct {
			Viewer       contract.Person    `json:"viewer"`
			Organization contract.Workspace `json:"organization"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	b, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil || len(b) > 64*1024 || json.Unmarshal(b, &result) != nil {
		return empty, ErrIdentity
	}
	if len(result.Errors) != 0 {
		return empty, ErrRejected
	}
	if !contract.ValidID(result.Data.Viewer.ID) || !contract.ValidID(result.Data.Organization.ID) {
		return empty, ErrIdentity
	}
	return contract.Identity{User: result.Data.Viewer, Workspace: result.Data.Organization}, nil
}
