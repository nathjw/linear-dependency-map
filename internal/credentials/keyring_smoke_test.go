package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
)

// Opt-in desktop check: uses a random disposable value, never a Linear key or
// the application's real keyring account. Run in an unlocked desktop session.
func TestOSKeyringSmoke(t *testing.T) {
	if os.Getenv("LDM_KEYRING_SMOKE") != "1" {
		t.Skip("I1: run LDM_KEYRING_SMOKE=1 go test ./internal/credentials -run '^TestOSKeyringSmoke$' -count=1 -timeout=30s in an unlocked desktop session")
	}
	ctx := context.Background()
	ring := OSKeyring{}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	service, account := "ldm-keyring-smoke", hex.EncodeToString(id)
	t.Cleanup(func() {
		if err := ring.Delete(ctx, service, account); err != nil && !errors.Is(err, ErrKeyMissing) {
			t.Error(err)
		}
	})
	if err := ring.Set(ctx, service, account, key); err != nil {
		t.Fatal(err)
	}
	got, err := ring.Get(ctx, service, account)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("desktop keyring round trip failed: %v", err)
	}
	if err := ring.Delete(ctx, service, account); err != nil {
		t.Fatal(err)
	}
	if _, err := ring.Get(ctx, service, account); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("deleted keyring entry still present: %v", err)
	}
}
