package credentials

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gofrs/flock"
)

var (
	ErrMissing        = errors.New("no saved Linear credential; run ldm auth set")
	ErrBusy           = errors.New("another credential operation is running; retry when it finishes")
	ErrKeyMissing     = errors.New("encryption key missing from the OS keyring; restore the keyring or run ldm auth clear then ldm auth set")
	ErrKeyLocked      = errors.New("OS keyring is locked or access was denied; unlock your login keyring and retry")
	ErrKeyUnavailable = errors.New("OS keyring unavailable; use your desktop login session with a running Secret Service/keyring and retry")
	ErrCorrupt        = errors.New("saved credential is corrupt, tampered with, or has the wrong encryption key; restore a matching backup or run ldm auth clear then ldm auth set")
	ErrStorage        = errors.New("cannot access private credential storage; check ~/.ldm ownership, permissions and free space")
	ErrWrite          = errors.New("credential write failed; retry after checking disk space and permissions; the encryption key has been retained")
	ErrClear          = errors.New("local credential cleanup failed; retry ldm auth clear after checking ~/.ldm permissions")
)

const keyringService = "ldm"
const envelopeAAD = "ldm.credentials:v1:aes-256-gcm"

type envelope struct {
	Version    int    `json:"version"`
	Cipher     string `json:"cipher"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

// FileStore retains one encryption key across replacements. Keyring creation is
// durable and verified before the first file commit; a failed file write never
// deletes that key. Thus either side of an interrupted rename stays decryptable.
// A lost/wrong key requires explicit clear, never destructive implicit recovery.
type FileStore struct {
	dir     string
	account string
	keyring Keyring
	rename  func(string, string) error
}

func NewFileStore(dir string, keyring Keyring) (*FileStore, error) {
	abs, err := filepath.Abs(dir)
	if err != nil || keyring == nil {
		return nil, ErrStorage
	}
	id := sha256.Sum256([]byte(abs))
	return &FileStore{dir: abs, account: "credentials-v1-" + hex.EncodeToString(id[:]), keyring: keyring, rename: os.Rename}, nil
}

func (s *FileStore) lock(ctx context.Context) (*flock.Flock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Mkdir(s.dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, ErrStorage
	}
	info, err := os.Lstat(s.dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrStorage
	}
	if err := os.Chmod(s.dir, 0700); err != nil {
		return nil, ErrStorage
	}
	path := filepath.Join(s.dir, "credentials.lock")
	if err := privateFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, ErrStorage
	}
	l := flock.New(path, flock.SetPermissions(0600))
	ok, err := l.TryLock()
	if err != nil {
		_ = l.Close()
		return nil, ErrStorage
	}
	if !ok {
		_ = l.Close()
		return nil, ErrBusy
	}
	return l, nil
}

func privateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrStorage
	}
	return os.Chmod(path, 0600)
}

func (s *FileStore) read() ([]byte, error) {
	path := filepath.Join(s.dir, "credentials.enc")
	if err := privateFile(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrMissing
		}
		return nil, ErrStorage
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrStorage
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16*1024+1))
	if err != nil {
		return nil, ErrStorage
	}
	if len(b) > 16*1024 {
		return nil, ErrCorrupt
	}
	return b, nil
}

func (s *FileStore) Load(ctx context.Context) ([]byte, error) {
	l, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	b, err := s.read()
	if err != nil {
		return nil, err
	}
	key, err := s.keyring.Get(ctx, keyringService, s.account)
	if err != nil {
		return nil, safeKeyringError(err)
	}
	defer clear(key)
	return decrypt(b, key)
}

// Set persists a key already validated by the CLI's identity client.
func (s *FileStore) Set(ctx context.Context, apiKey []byte) error {
	if !ValidAPIKey(apiKey) {
		return errors.New("invalid API key format; run ldm auth set")
	}
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer l.Close()
	old, err := s.read()
	if err != nil && !errors.Is(err, ErrMissing) {
		return err
	}
	hadFile := err == nil
	key, err := s.keyring.Get(ctx, keyringService, s.account)
	if errors.Is(err, ErrKeyMissing) && !hadFile {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return ErrWrite
		}
		defer clear(key)
		if err = s.keyring.Set(ctx, keyringService, s.account, key); err != nil {
			return safeKeyringError(err)
		}
		// Verify persistence before committing anything. Leave an orphan key on
		// failure: it is reusable by the next set and removable by clear.
		var saved []byte
		saved, err = s.keyring.Get(ctx, keyringService, s.account)
		defer clear(saved)
		if err != nil {
			return safeKeyringError(err)
		}
		if !bytes.Equal(saved, key) {
			return ErrCorrupt
		}
	} else if err != nil {
		return safeKeyringError(err)
	}
	defer clear(key)
	if len(key) != 32 {
		return ErrCorrupt
	}
	if hadFile {
		plain, err := decrypt(old, key)
		clear(plain)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := encrypt(apiKey, key)
	if err != nil {
		return ErrWrite
	}
	return s.write(b)
}

func (s *FileStore) Clear(ctx context.Context) error {
	l, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer l.Close()
	// Remove all ciphertext (including interrupted temp writes), then fsync
	// the directory BEFORE deleting the key. config.json is never touched.
	paths, err := filepath.Glob(filepath.Join(s.dir, ".credentials-*.tmp"))
	if err != nil {
		return ErrClear
	}
	paths = append(paths, filepath.Join(s.dir, "credentials.enc"))
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrClear
		}
	}
	if err := syncDir(s.dir); err != nil {
		return ErrClear
	}
	if err := s.keyring.Delete(ctx, keyringService, s.account); err != nil && !errors.Is(err, ErrKeyMissing) {
		return errors.Join(errors.New("local ciphertext removed; retry ldm auth clear to remove its remaining keyring entry"), safeKeyringError(err))
	}
	return nil
}

func (s *FileStore) write(b []byte) error {
	f, err := os.CreateTemp(s.dir, ".credentials-*.tmp")
	if err != nil {
		return ErrWrite
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return ErrWrite
	}
	if _, err := f.Write(b); err != nil {
		return ErrWrite
	}
	if err := f.Sync(); err != nil {
		return ErrWrite
	}
	if err := f.Close(); err != nil {
		return ErrWrite
	}
	if err := s.rename(f.Name(), filepath.Join(s.dir, "credentials.enc")); err != nil {
		return ErrWrite
	}
	// Failure after rename is an uncertain commit, not a reason to roll back
	// or delete the key. Both the previous and new file use the retained key.
	if err := syncDir(s.dir); err != nil {
		return ErrWrite
	}
	return nil
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	} // Windows does not support directory fsync.
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func encrypt(plain, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, ErrCorrupt
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrCorrupt
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrCorrupt
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, ErrWrite
	}
	return json.Marshal(envelope{1, "AES-256-GCM", nonce, aead.Seal(nil, nonce, plain, []byte(envelopeAAD))})
}

func decrypt(b, key []byte) ([]byte, error) {
	var e envelope
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		return nil, ErrCorrupt
	}
	if d.Decode(new(any)) != io.EOF || e.Version != 1 || e.Cipher != "AES-256-GCM" || len(key) != 32 {
		return nil, ErrCorrupt
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrCorrupt
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(e.Nonce) != aead.NonceSize() {
		return nil, ErrCorrupt
	}
	plain, err := aead.Open(nil, e.Nonce, e.Ciphertext, []byte(envelopeAAD))
	if err != nil || !ValidAPIKey(plain) {
		clear(plain)
		return nil, ErrCorrupt
	}
	return plain, nil
}

func ValidAPIKey(key []byte) bool {
	if len(key) == 0 || len(key) > 4096 {
		return false
	}
	for _, c := range key {
		if c <= ' ' || c >= 127 {
			return false
		}
	}
	return true
}

var _ Store = (*FileStore)(nil)
