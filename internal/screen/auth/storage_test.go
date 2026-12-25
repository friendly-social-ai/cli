package auth

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	sdk "git.getfriend.ly/ai/golang-sdk"
)

func TestSavedLogin(t *testing.T) {
	// brackets are special in file patterns
	home := filepath.Join(t.TempDir(), "[home]")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("LocalAppData", home)
	if user, err := Load(); user != nil || err != nil {
		t.Fatalf("Load() = %v, %v before any login", user, err)
	}

	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}

	// a login that an older version saved
	path := filepath.Join(dir, "friendly", "user.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(`{"id":7,"token":"secret","accessHash":"hash"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	user, err := Load()
	if err != nil || user == nil || user.Id.Value() != 7 || user.Token.Value() != "secret" {
		t.Fatalf("Load() = %v, %v", user, err)
	}

	user.Id = sdk.NewUserId(8)
	if err := Save(user); err != nil {
		t.Fatal(err)
	}

	if user, err = Load(); err != nil || user.Id.Value() != 8 {
		t.Errorf("Load() = %v, %v after Save", user, err)
	}

	if err := Clear(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the login is still there: %v", err)
	}
}
