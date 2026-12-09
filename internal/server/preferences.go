package server

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

// MemoryPreferences is deliberately process-local; fixture mode never touches
// ~/.ldm. JSON copies prevent shared slices/maps escaping the mutex.
type MemoryPreferences struct {
	mu   sync.Mutex
	data []byte
}

func NewMemoryPreferences(p contract.Preferences) (*MemoryPreferences, error) {
	m := &MemoryPreferences{}
	err := m.Save(context.Background(), p)
	return m, err
}
func (m *MemoryPreferences) Load(ctx context.Context) (contract.Preferences, error) {
	if err := ctx.Err(); err != nil {
		return contract.Preferences{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var p contract.Preferences
	err := json.Unmarshal(m.data, &p)
	return p, err
}
func (m *MemoryPreferences) Save(ctx context.Context, p contract.Preferences) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := contract.ValidatePreferences(p); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = b
	return nil
}

var _ contract.PreferenceStore = (*MemoryPreferences)(nil)
