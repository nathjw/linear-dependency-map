package credentials

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

type fakeKeyring struct {
	mu                        sync.Mutex
	key                       []byte
	getErr, setErr, deleteErr error
	sets                      int
}

func (k *fakeKeyring) Get(context.Context, string, string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.getErr != nil {
		return nil, k.getErr
	}
	if k.key == nil {
		return nil, ErrKeyMissing
	}
	return bytes.Clone(k.key), nil
}
func (k *fakeKeyring) Set(_ context.Context, _, _ string, key []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sets++
	if k.setErr != nil {
		return k.setErr
	}
	k.key = bytes.Clone(key)
	return nil
}
func (k *fakeKeyring) Delete(context.Context, string, string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.deleteErr != nil {
		return k.deleteErr
	}
	if k.key == nil {
		return ErrKeyMissing
	}
	k.key = nil
	return nil
}
func testStore(t *testing.T) (*FileStore, *fakeKeyring) {
	t.Helper()
	ring := &fakeKeyring{}
	store, err := NewFileStore(filepath.Join(t.TempDir(), ".ldm"), ring)
	if err != nil {
		t.Fatal(err)
	}
	return store, ring
}
func mustSet(t *testing.T, s *FileStore, key string) {
	t.Helper()
	if err := s.Set(context.Background(), []byte(key)); err != nil {
		t.Fatal(err)
	}
}
func wantLoad(t *testing.T, s *FileStore, want string) {
	t.Helper()
	got, err := s.Load(context.Background())
	if err != nil || string(got) != want {
		t.Fatalf("credential round trip failed: %v", err)
	}
}
func disk(t *testing.T, s *FileStore) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, "credentials.enc"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSetLoadReplacementClearAndPermissions(t *testing.T) {
	s, ring := testStore(t)
	ctx := context.Background()
	if _, err := s.Load(ctx); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	const first = "lin_api_test_first_secret"
	const second = "lin_api_test_second_secret"
	mustSet(t, s, first)
	wantLoad(t, s, first)
	before := disk(t, s)
	encryptionKey := bytes.Clone(ring.key)
	mustSet(t, s, second)
	wantLoad(t, s, second)
	after := disk(t, s)
	var a, b envelope
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		t.Fatal("invalid envelope")
	}
	if bytes.Equal(a.Nonce, b.Nonce) {
		t.Fatal("nonce reused")
	}
	if !bytes.Equal(ring.key, encryptionKey) || ring.sets != 1 {
		t.Fatal("replacement rotated the encryption key")
	}
	// The persisted directory may contain only ciphertext, metadata, and a lock.
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		path := filepath.Join(s.dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range [][]byte{[]byte(first), []byte(second), encryptionKey, []byte(base64.StdEncoding.EncodeToString(encryptionKey))} {
			if bytes.Contains(data, secret) {
				t.Fatal("secret persisted in plaintext")
			}
		}
		if runtime.GOOS != "windows" {
			info, _ := os.Stat(path)
			if info.Mode().Perm() != 0600 {
				t.Fatalf("file permissions: %o", info.Mode().Perm())
			}
		}
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(s.dir)
		if info.Mode().Perm() != 0700 {
			t.Fatalf("directory permissions: %o", info.Mode().Perm())
		}
	}
	prefs := []byte(`{"selection":"keep-me"}`)
	if err := os.WriteFile(filepath.Join(s.dir, "config.json"), prefs, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, ".credentials-interrupted.tmp"), before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(ctx); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	if ring.key != nil {
		t.Fatal("keyring entry not removed")
	}
	savedPrefs, _ := os.ReadFile(filepath.Join(s.dir, "config.json"))
	if !bytes.Equal(savedPrefs, prefs) {
		t.Fatal("clear changed preferences")
	}
	temps, _ := filepath.Glob(filepath.Join(s.dir, ".credentials-*.tmp"))
	if len(temps) != 0 {
		t.Fatal("clear left ciphertext temp files")
	}
	if err := s.Clear(ctx); err != nil {
		t.Fatalf("clear must be idempotent: %v", err)
	}
}

func TestTamperWrongMissingKeyAndCorruptFiles(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*envelope)
	}{
		{"ciphertext", func(e *envelope) { e.Ciphertext[0] ^= 1 }},
		{"nonce", func(e *envelope) { e.Nonce[0] ^= 1 }},
		{"short nonce", func(e *envelope) { e.Nonce = e.Nonce[:1] }},
		{"version", func(e *envelope) { e.Version++ }},
		{"cipher", func(e *envelope) { e.Cipher = "other" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			mustSet(t, s, "saved-secret")
			var e envelope
			_ = json.Unmarshal(disk(t, s), &e)
			tc.mutate(&e)
			b, _ := json.Marshal(e)
			if err := os.WriteFile(filepath.Join(s.dir, "credentials.enc"), b, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(context.Background()); !errors.Is(err, ErrCorrupt) {
				t.Fatal(err)
			}
			if err := s.Set(context.Background(), []byte("replacement")); !errors.Is(err, ErrCorrupt) {
				t.Fatal(err)
			}
			if !bytes.Equal(b, disk(t, s)) {
				t.Fatal("failed replacement changed file")
			}
		})
	}
	for _, raw := range []string{"{", `{}`, `{"version":99}`, strings.Repeat("x", 17000)} {
		t.Run("corrupt", func(t *testing.T) {
			s, _ := testStore(t)
			mustSet(t, s, "saved-secret")
			_ = os.WriteFile(filepath.Join(s.dir, "credentials.enc"), []byte(raw), 0600)
			if _, err := s.Load(context.Background()); !errors.Is(err, ErrCorrupt) {
				t.Fatal(err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		key  []byte
		want error
	}{
		{"wrong", bytes.Repeat([]byte{1}, 32), ErrCorrupt}, {"short", []byte("bad"), ErrCorrupt}, {"lost", nil, ErrKeyMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ring := testStore(t)
			mustSet(t, s, "saved-secret")
			before := disk(t, s)
			ring.key = tc.key
			if _, err := s.Load(context.Background()); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			if err := s.Set(context.Background(), []byte("new-secret")); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			if !bytes.Equal(before, disk(t, s)) {
				t.Fatal("lost key destroyed old credential")
			}
		})
	}
}

func TestKeyringFailuresAreRedactedAndPreserveCredential(t *testing.T) {
	for _, failure := range []error{ErrKeyLocked, ErrKeyUnavailable, errors.New("provider echoed saved-secret")} {
		s, ring := testStore(t)
		mustSet(t, s, "saved-secret")
		before := disk(t, s)
		ring.getErr = failure
		for _, err := range []error{s.Set(context.Background(), []byte("new-secret")), func() error { _, e := s.Load(context.Background()); return e }()} {
			if err == nil || strings.Contains(err.Error(), "saved-secret") {
				t.Fatal("unsafe keyring error")
			}
		}
		if !bytes.Equal(before, disk(t, s)) {
			t.Fatal("failed replacement changed file")
		}
	}
	s, ring := testStore(t)
	ring.setErr = errors.New("provider echoed encryption-key")
	if err := s.Set(context.Background(), []byte("secret")); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "credentials.enc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("committed file without key")
	}
	ring.setErr = nil
	mustSet(t, s, "secret")
	ring.deleteErr = ErrKeyLocked
	if err := s.Clear(context.Background()); !errors.Is(err, ErrKeyLocked) {
		t.Fatal(err)
	}
	if _, err := s.Load(context.Background()); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	if ring.key == nil {
		t.Fatal("expected retryable orphan key")
	}
	ring.deleteErr = nil
	if err := s.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicWriteFailureAndInterruptedCommit(t *testing.T) {
	for _, initial := range []bool{true, false} {
		t.Run(map[bool]string{true: "initial", false: "replacement"}[initial], func(t *testing.T) {
			s, ring := testStore(t)
			if !initial {
				mustSet(t, s, "old-secret")
			}
			s.rename = func(string, string) error { return errors.New("simulated atomic rename failure with new-secret") }
			if err := s.Set(context.Background(), []byte("new-secret")); !errors.Is(err, ErrWrite) {
				t.Fatal(err)
			}
			if len(ring.key) != 32 {
				t.Fatal("write failure deleted reusable key")
			}
			if initial {
				if _, err := s.Load(context.Background()); !errors.Is(err, ErrMissing) {
					t.Fatal(err)
				}
			} else {
				wantLoad(t, s, "old-secret")
			}
			temps, _ := filepath.Glob(filepath.Join(s.dir, ".credentials-*.tmp"))
			if len(temps) != 0 {
				t.Fatal("temp file not cleaned")
			}
			s.rename = os.Rename
			mustSet(t, s, "new-secret")
			wantLoad(t, s, "new-secret")
			if ring.sets != 1 {
				t.Fatal("retry replaced encryption key")
			}
			s.rename = func(from, to string) error {
				if err := os.Rename(from, to); err != nil {
					return err
				}
				return errors.New("uncertain commit after rename")
			}
			if err := s.Set(context.Background(), []byte("committed-secret")); !errors.Is(err, ErrWrite) {
				t.Fatal(err)
			}
			wantLoad(t, s, "committed-secret")
		})
	}
}

func TestConcurrentMutationAndCrashRelease(t *testing.T) {
	s, ring := testStore(t)
	mustSet(t, s, "old-secret")
	entered, release := make(chan struct{}), make(chan struct{})
	s.rename = func(from, to string) error { close(entered); <-release; return os.Rename(from, to) }
	done := make(chan error, 1)
	go func() { done <- s.Set(context.Background(), []byte("new-secret")) }()
	<-entered
	other, _ := NewFileStore(s.dir, ring)
	for _, operation := range []func(context.Context) error{func(ctx context.Context) error { return other.Set(ctx, []byte("racing-secret")) }, other.Clear} {
		if err := operation(context.Background()); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wantLoad(t, other, "new-secret")
	// A separate process exits while holding the OS lock. No stale-lock deletion
	// or PID guessing is necessary, and a subsequent process can mutate safely.
	command := exec.Command(os.Args[0], "-test.run=^TestLockCrashHelper$")
	command.Env = append(os.Environ(), "LDM_TEST_LOCK_DIR="+s.dir)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("lock helper: %v %s", err, output)
	}
	mustSet(t, other, "after-crash")
	wantLoad(t, other, "after-crash")
}
func TestLockCrashHelper(t *testing.T) {
	dir := os.Getenv("LDM_TEST_LOCK_DIR")
	if dir == "" {
		return
	}
	s, _ := NewFileStore(dir, &fakeKeyring{})
	if _, err := s.lock(context.Background()); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestSymlinkRefusalAndExistingModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions and symlinks")
	}
	s, _ := testStore(t)
	target := t.TempDir()
	if err := os.Symlink(target, s.dir); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(context.Background(), []byte("secret")); !errors.Is(err, ErrStorage) {
		t.Fatal(err)
	}
	_ = os.Remove(s.dir)
	_ = os.Mkdir(s.dir, 0755)
	mustSet(t, s, "secret")
	_ = os.Chmod(s.dir, 0755)
	_ = os.Chmod(filepath.Join(s.dir, "credentials.enc"), 0644)
	wantLoad(t, s, "secret")
	info, _ := os.Stat(s.dir)
	if info.Mode().Perm() != 0700 {
		t.Fatal("directory mode not repaired")
	}
	info, _ = os.Stat(filepath.Join(s.dir, "credentials.enc"))
	if info.Mode().Perm() != 0600 {
		t.Fatal("file mode not repaired")
	}
	_ = os.Remove(filepath.Join(s.dir, "credentials.enc"))
	_ = os.Symlink(filepath.Join(target, "untouched"), filepath.Join(s.dir, "credentials.enc"))
	if err := s.Set(context.Background(), []byte("secret")); !errors.Is(err, ErrStorage) {
		t.Fatal(err)
	}
}

func TestProviderErrorClassificationAndInput(t *testing.T) {
	for _, tc := range []struct{ input, want error }{{keyring.ErrNotFound, ErrKeyMissing}, {errors.New("org.freedesktop.Secret.Error.IsLocked"), ErrKeyLocked}, {errors.New("user dismissed prompt"), ErrKeyLocked}, {errors.New("no dbus: secret"), ErrKeyUnavailable}} {
		if got := providerError(tc.input); got != tc.want {
			t.Fatalf("classification %v", got)
		}
	}
	s, _ := testStore(t)
	for _, key := range []string{"", "white space", "line\nbreak", strings.Repeat("x", 4097)} {
		if err := s.Set(context.Background(), []byte(key)); err == nil {
			t.Fatal("accepted malformed key")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Set(ctx, []byte("valid")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := s.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Clear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type interruptedKeyring struct {
	fakeKeyring
	failAfterSet bool
	failReadback bool
}

func (k *interruptedKeyring) Set(ctx context.Context, service, account string, key []byte) error {
	if err := k.fakeKeyring.Set(ctx, service, account, key); err != nil {
		return err
	}
	if k.failAfterSet {
		return errors.New("simulated lost response after keyring persisted the key")
	}
	return nil
}
func (k *interruptedKeyring) Get(ctx context.Context, service, account string) ([]byte, error) {
	if k.failReadback && k.sets > 0 {
		return nil, ErrKeyLocked
	}
	return k.fakeKeyring.Get(ctx, service, account)
}
func TestInterruptedKeyringCreationIsRecoverable(t *testing.T) {
	for _, stage := range []string{"set response", "readback"} {
		t.Run(stage, func(t *testing.T) {
			ring := &interruptedKeyring{failAfterSet: stage == "set response", failReadback: stage == "readback"}
			s, err := NewFileStore(filepath.Join(t.TempDir(), ".ldm"), ring)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Set(context.Background(), []byte("secret")); err == nil {
				t.Fatal("expected keyring failure")
			}
			if _, err := os.Stat(filepath.Join(s.dir, "credentials.enc")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("file committed before verified keyring storage")
			}
			saved := bytes.Clone(ring.key)
			ring.failAfterSet = false
			ring.failReadback = false
			mustSet(t, s, "secret")
			wantLoad(t, s, "secret")
			if ring.sets != 1 || !bytes.Equal(saved, ring.key) {
				t.Fatal("retry replaced the persisted encryption key")
			}
		})
	}
}
