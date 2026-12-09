// Package credentials protects local API credentials using the OS keyring.
// Secrets must never be added to internal/contract or returned by HTTP handlers.
package credentials

import "context"

// Keyring stores the random AES-256 key, not the encrypted credential file.
// Implementations return redacted, actionable errors. A cancelled operation must
// stop its provider work before returning, since the caller then releases its
// store lock. Tests inject a fake.
type Keyring interface {
	Get(ctx context.Context, service, account string) ([]byte, error)
	Set(ctx context.Context, service, account string, key []byte) error
	Delete(ctx context.Context, service, account string) error
}

type Store interface {
	Load(context.Context) ([]byte, error)
	Set(context.Context, []byte) error
	Clear(context.Context) error
}
