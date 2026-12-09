// Package credentials is owned by Lane 1 (A1). F0 defines only the OS boundary.
// Secrets must never be added to internal/contract or returned by HTTP handlers.
package credentials

import "context"

// Keyring stores the random AES-256 key, not the encrypted credential file.
// Implementations distinguish missing, locked and unavailable keyrings in A1.
// Tests inject a fake; F0 never reads or writes the user's actual keyring.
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
