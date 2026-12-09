package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

var ErrPreferences = errors.New("cannot read or save valid local preferences in ~/.ldm/config.json")

const maxPreferences = 64 << 10

type FilePreferences struct {
	dir string
	mu  sync.Mutex
}

// NewFilePreferences accepts the .ldm directory from CLI assembly, not an HTTP
// path. Preferences never read or modify credentials.enc or keyring entries.
func NewFilePreferences(dir string) (*FilePreferences, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, ErrPreferences
	}
	return &FilePreferences{dir: absolute}, nil
}
func emptyPreferences() contract.Preferences {
	return contract.Preferences{ContractVersion: contract.Version, Review: contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{}}}
}
func canonicalPreferences(p contract.Preferences) (contract.Preferences, error) {
	if contract.ValidatePreferences(p) != nil {
		return contract.Preferences{}, ErrPreferences
	}
	if p.Selection != nil {
		s, _ := contract.CanonicalSelection(*p.Selection)
		p.Selection = &s
	}
	return p, nil
}
func (s *FilePreferences) directory(create bool) error {
	info, err := os.Lstat(s.dir)
	if errors.Is(err, os.ErrNotExist) && create {
		if os.Mkdir(s.dir, 0700) != nil {
			return ErrPreferences
		}
		info, err = os.Lstat(s.dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrPreferences
	}
	if os.Chmod(s.dir, 0700) != nil {
		return ErrPreferences
	}
	return nil
}
func (s *FilePreferences) Load(ctx context.Context) (contract.Preferences, error) {
	if ctx.Err() != nil {
		return contract.Preferences{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.directory(false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return emptyPreferences(), nil
		}
		return contract.Preferences{}, ErrPreferences
	}
	path := filepath.Join(s.dir, "config.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return emptyPreferences(), nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPreferences {
		return contract.Preferences{}, ErrPreferences
	}
	if os.Chmod(path, 0600) != nil {
		return contract.Preferences{}, ErrPreferences
	}
	file, err := os.Open(path)
	if err != nil {
		return contract.Preferences{}, ErrPreferences
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPreferences+1))
	if err != nil || len(data) > maxPreferences {
		return contract.Preferences{}, ErrPreferences
	}
	var p contract.Preferences
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF {
		return contract.Preferences{}, ErrPreferences
	}
	if ctx.Err() != nil {
		return contract.Preferences{}, ctx.Err()
	}
	return canonicalPreferences(p)
}
func (s *FilePreferences) Save(ctx context.Context, p contract.Preferences) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p, err := canonicalPreferences(p)
	if err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil || len(data) > maxPreferences {
		return ErrPreferences
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.directory(true) != nil {
		return ErrPreferences
	}
	path := filepath.Join(s.dir, "config.json")
	if info, e := os.Lstat(path); e == nil {
		if !info.Mode().IsRegular() {
			return ErrPreferences
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return ErrPreferences
	}
	file, err := os.CreateTemp(s.dir, ".config-*.tmp")
	if err != nil {
		return ErrPreferences
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if file.Chmod(0600) != nil {
		return ErrPreferences
	}
	if _, err = file.Write(data); err != nil {
		return ErrPreferences
	}
	if file.Sync() != nil || file.Close() != nil {
		return ErrPreferences
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if os.Rename(file.Name(), path) != nil {
		return ErrPreferences
	}
	if runtime.GOOS != "windows" {
		dir, err := os.Open(s.dir)
		if err != nil {
			return ErrPreferences
		}
		defer dir.Close()
		if dir.Sync() != nil {
			return ErrPreferences
		}
	}
	return nil
}

var _ contract.PreferenceStore = (*FilePreferences)(nil)
