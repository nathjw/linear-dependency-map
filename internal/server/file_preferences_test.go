package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

func TestFilePreferencesRoundTripPermissionsAndCredentialSeparation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".ldm")
	store, _ := NewFilePreferences(dir)
	p, err := store.Load(context.Background())
	if err != nil || p.Selection != nil || p.Review.StateIDsByTeam == nil {
		t.Fatal(p, err)
	}
	p.Selection = &contract.Selection{TeamID: "team", ProjectID: "project", Milestones: contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2", "m1", "m2"}, IncludeNoMilestone: true}}
	p.Review.StateIDsByTeam["team"] = []contract.ID{"state"}
	p.Review.StateIDsByTeam["disabled"] = []contract.ID{}
	if err := store.Save(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	credential := filepath.Join(dir, "credentials.enc")
	if err := os.WriteFile(credential, []byte("encrypted canary"), 0600); err != nil {
		t.Fatal(err)
	}
	restored, _ := NewFilePreferences(dir)
	got, err := restored.Load(context.Background())
	if err != nil || !reflect.DeepEqual(got.Selection.Milestones.IDs, []contract.ID{"m1", "m2"}) || got.Review.StateIDsByTeam["disabled"] == nil || !reflect.DeepEqual(got.Review, p.Review) {
		t.Fatal(got, err)
	}
	if err := store.Save(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(credential)
	if string(b) != "encrypted canary" {
		t.Fatal("credential overwritten")
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, "config.json"): 0600} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != want {
				t.Fatal(path, info, err)
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatal("temporary file leaked", entries)
	}
}
func TestPreferenceRestoreRejectsInvalidAndSecretFields(t *testing.T) {
	valid := `{"contractVersion":"ldm.v1","selection":null,"review":{"stateIdsByTeam":{}}}`
	for _, body := range []string{
		`null`, `{}`, valid + ` {}`, strings.Replace(valid, `ldm.v1`, `ldm.v2`, 1), strings.Replace(valid, `"selection":null`, `"key":"lin_api_CANARY","selection":null`, 1),
		strings.Replace(valid, `"stateIdsByTeam":{}`, `"stateIdsByTeam":{"team":null}`, 1),
		strings.Replace(valid, `"selection":null`, `"selection":{"teamId":"team","projectId":"project","milestones":{"mode":"explicit","ids":[],"includeNoMilestone":false}}`, 1),
		strings.Repeat("x", maxPreferences+1),
	} {
		t.Run(body[:min(35, len(body))], func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			_ = os.WriteFile(path, []byte(body), 0600)
			store, _ := NewFilePreferences(dir)
			if _, err := store.Load(context.Background()); !errors.Is(err, ErrPreferences) || strings.Contains(err.Error(), "lin_api_CANARY") {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(path)
			if string(after) != body {
				t.Fatal("invalid preference restore modified disk")
			}
		})
	}
}
func TestPreferenceSaveFailurePreservesPreviousAndRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	store, _ := NewFilePreferences(dir)
	p := emptyPreferences()
	if err := store.Save(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	invalid := p
	invalid.ContractVersion = "wrong"
	if store.Save(context.Background(), invalid) == nil {
		t.Fatal("invalid save")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(store.Save(ctx, p), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if _, err := store.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if string(before) != string(after) {
		t.Fatal("failed write replaced preferences")
	}
	_ = os.Remove(filepath.Join(dir, "config.json"))
	target := filepath.Join(t.TempDir(), "target")
	_ = os.WriteFile(target, []byte("keep"), 0600)
	if err := os.Symlink(target, filepath.Join(dir, "config.json")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if store.Save(context.Background(), p) == nil {
		t.Fatal("followed config symlink")
	}
	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("read config symlink")
	}
	content, _ := os.ReadFile(target)
	if string(content) != "keep" {
		t.Fatal("changed link target")
	}
	link := filepath.Join(t.TempDir(), "linked")
	_ = os.Symlink(dir, link)
	linked, _ := NewFilePreferences(link)
	if linked.Save(context.Background(), p) == nil {
		t.Fatal("followed directory symlink")
	}
}
func TestPreferencesHTTPAllowlistAndReviewMapping(t *testing.T) {
	service, _, _, _ := mapSetup(t)
	store, _ := NewFilePreferences(t.TempDir())
	handler, _ := New(Options{Selectors: service.loader, Maps: service, Preferences: store, Assets: fstestAssets()})
	p := emptyPreferences()
	p.Review.StateIDsByTeam["team"] = []contract.ID{"review-state"}
	b, _ := json.Marshal(p)
	if got := requestHTTP(handler, "PUT", "/api/v1/preferences", string(b)); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	got := requestHTTP(handler, "GET", "/api/v1/preferences", "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), "review-state") {
		t.Fatal(got.Body.String())
	}
	b = []byte(strings.Replace(string(b), `"selection":null`, `"selection":null,"apiKey":"lin_api_CANARY"`, 1))
	bad := requestHTTP(handler, "PUT", "/api/v1/preferences", string(b))
	if bad.Code != 400 || strings.Contains(bad.Body.String(), "lin_api_CANARY") {
		t.Fatal(bad.Body.String())
	}
}
