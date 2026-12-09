package credentials

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/zalando/go-keyring"
)

// OSKeyring adapts platform storage. No raw provider errors leave this boundary:
// some platforms include command arguments (including secrets) in errors.
type OSKeyring struct{}

func (OSKeyring) Get(ctx context.Context, service, account string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v, err := keyring.Get(service, account)
	if err != nil {
		return nil, providerError(err)
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil || len(b) != 32 {
		clear(b)
		return nil, ErrCorrupt
	}
	return b, nil
}
func (OSKeyring) Set(ctx context.Context, service, account string, key []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return providerError(keyring.Set(service, account, base64.StdEncoding.EncodeToString(key)))
}
func (OSKeyring) Delete(ctx context.Context, service, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return providerError(keyring.Delete(service, account))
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
