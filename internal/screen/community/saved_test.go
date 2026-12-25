package community

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

// start returns a screen that user logged in to, like after a start of the app.
func start(user int64) screen.Model {
	var model screen.Model = New(nil, nil, person.NewFaces(nil, nil), true, 4)
	model, _ = model.Update(auth.LoginMsg{User: &sdk.Authorization{Id: sdk.NewUserId(user)}})
	model, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return model
}

// write opens the composer for a new post and types text.
func write(model screen.Model, text string) screen.Model {
	model, _ = model.Update(newPostMsg{})
	model, _ = model.Update(ui.FocusMsg{})
	model, _ = model.Update(tea.PasteMsg{Content: text})
	return model
}

func shows(model screen.Model, text string) bool {
	return strings.Contains(ansi.Strip(model.View()), text)
}

func setCache(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("TMPDIR", t.TempDir())
	// the same folders on Windows
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("TMP", t.TempDir())
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}

	return filepath.Join(dir, "friendly")
}

func TestDraftSurvivesQuitting(t *testing.T) {
	setCache(t)
	write(start(1), "half a thought").Update(screen.FlushMsg{})

	model, _ := start(1).Update(newPostMsg{})
	if !shows(model, "half a thought") {
		t.Errorf("composer after a restart misses the draft:\n%s", ansi.Strip(model.View()))
	}

	other, _ := start(2).Update(newPostMsg{})
	if shows(other, "half a thought") {
		t.Error("another account sees the draft")
	}
}

func TestLogoutDeletesSavedData(t *testing.T) {
	dir := setCache(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeImage(w) }))
	defer server.Close()
	opened, err := NewService(nil).saveImage(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	model, _ := write(start(1), "secret").Update(screen.FlushMsg{})
	if files, _ := os.ReadDir(dir); len(files) == 0 {
		t.Fatal("nothing saved before the logout")
	}

	model.Update(auth.LogoutMsg{})
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("logout left %v", files)
	}

	if _, err := os.Stat(opened); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("logout left the opened image: %v", err)
	}
}

func TestExpiredSessionKeepsDrafts(t *testing.T) {
	setCache(t)
	write(start(1), "half a thought").Update(auth.LogoutMsg{Expired: true})
	if model, _ := start(1).Update(newPostMsg{}); !shows(model, "half a thought") {
		t.Error("the draft is gone after the session expired")
	}
}
