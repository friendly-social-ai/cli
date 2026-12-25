package community

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// server answers requests by path and keeps the last body sent to each. Paths without an answer fail.
type server struct {
	answers, bodies map[string]string
}

func (s server) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		body, _ := io.ReadAll(req.Body)
		s.bodies[req.URL.Path] = string(body)
	}

	answer, ok := s.answers[req.URL.Path]
	if !ok {
		return nil, errors.New("offline")
	}

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))}, nil
}

// online returns a logged in screen that talks to the returned server.
func online(t *testing.T, answers map[string]string) (screen.Model, server) {
	t.Helper()
	setCache(t)
	s := server{answers, make(map[string]string)}
	client := sdk.NewClient().WithHTTPClient(&http.Client{Transport: s})
	var model screen.Model = New(NewService(client), nil, person.NewFaces(nil, nil), true, 4)
	model, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return login(model, 1), s
}

func login(model screen.Model, user int64) screen.Model {
	model, _ = model.Update(auth.LoginMsg{User: &sdk.Authorization{Id: sdk.NewUserId(user)}})
	return model
}

// answer runs cmd and gives the screen what it returns.
func answer(model screen.Model, cmd tea.Cmd) screen.Model {
	msg := cmd()
	if target, ok := msg.(router.TargetMsg); ok {
		msg = target.Inner
	}

	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			model = answer(model, cmd)
		}

		return model
	}

	model, _ = model.Update(msg)
	return model
}

// kim is the answer with the friends of a user who has one.
const kim = `{"friends":[{"id":2,"nickname":"kim"}]}`

func ownPost(id int64, text string) sdk.CommunityPost {
	return sdk.CommunityPost{Type: "plain", Id: sdk.NewCommunityPostId(id), Rich: &sdk.RichDetails{Markdown: text},
		Owner: &sdk.UserDetails{Id: sdk.NewUserId(1)}}
}

func TestDraftsStayWithTheirPost(t *testing.T) {
	model, _ := online(t, nil)
	model = write(model, "for everyone")
	model, _ = model.Update(closeMsg{})
	model, _ = model.Update(OpenMsg{Post: ownPost(7, "hello")})
	model, _ = model.Update(composeMsg{})
	if shows(model, "for everyone") {
		t.Error("a reply starts with the draft of a new post")
	}

	model, _ = model.Update(newPostMsg{})
	if !shows(model, "for everyone") {
		t.Error("the draft of a new post is gone after a reply")
	}
}

func TestFailedEditKeepsText(t *testing.T) {
	model, sent := online(t, nil)
	model, _ = model.Update(OpenMsg{Post: ownPost(7, "hello")})
	model, _ = model.Update(editMsg{})
	model, _ = model.Update(ui.FocusMsg{})
	model, _ = model.Update(tea.PasteMsg{Content: "again "})
	model, cmd := model.Update(submitMsg{})
	model = answer(model, cmd)
	if body := sent.bodies["/community/7/edit"]; !strings.Contains(body, "again ") {
		t.Errorf("sent %q", body)
	}

	if !model.(Screen).Unsaved() || !shows(model, "again ") {
		t.Error("the edit is gone after it failed to save")
	}
}

func TestUploads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cat.png")
	var cat bytes.Buffer
	writeImage(&cat)
	if err := os.WriteFile(path, cat.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	model, _ := online(t, nil)
	model, cmd := write(model, "look").Update(tea.PasteMsg{Content: path})
	if !shows(model, "[image 1]") {
		t.Error("nothing stands for the image while it uploads")
	}

	if model = answer(model, cmd); shows(model, "[image 1]") || !shows(model, "look") {
		t.Error("a failed upload should leave only the text")
	}

	model, sent := online(t, map[string]string{"/files/upload": `{"id":5,"accessHash":"hash"}`})
	model, cmd = write(model, "look").Update(tea.PasteMsg{Content: path})
	model, _ = answer(model, cmd).Update(submitMsg{})
	_, cmd = model.Update(screen.FlushMsg{})
	answer(model, cmd)
	if body := sent.bodies["/community"]; !strings.Contains(body, "/files/download/5/hash)") {
		t.Errorf("posted %q without the image", body)
	}
}

func TestEnterOpensTypedFolder(t *testing.T) {
	model, _ := online(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}

	model, _ = model.Update(newPostMsg{})
	model, _ = model.Update(attachMsg{})
	model, _ = model.Update(tea.PasteMsg{Content: "empty" + string(filepath.Separator)})
	model, _ = model.Update(attachDoneMsg{})
	if shows(model, "[image 1]") || !shows(model, "attach image") {
		t.Error("enter on an empty folder uploads it")
	}
}

func TestUndoBringsBackText(t *testing.T) {
	model, _ := online(t, nil)
	model, _ = write(model, "too soon").Update(submitMsg{})
	if model.(Screen).Typing() {
		t.Error("the composer is open after sending")
	}

	if model, _ = model.Update(undoMsg{}); !model.(Screen).Typing() || !shows(model, "too soon") {
		t.Error("undo doesn't open the text again")
	}
}

func TestMentionReachesServer(t *testing.T) {
	model, sent := online(t, map[string]string{"/network/details": kim})
	model, friends := model.Update(newPostMsg{})
	model = write(answer(model, friends), "@ki")
	model, _ = model.Update(mentionMsg{})
	model, _ = model.Update(submitMsg{})
	model, cmd := model.Update(screen.FlushMsg{})
	answer(model, cmd)
	if body := sent.bodies["/community"]; !strings.Contains(body, `"entities":{"0":`) {
		t.Errorf("posted %q without the mention", body)
	}
}

func TestNextAccountSeesNoFriends(t *testing.T) {
	model, _ := online(t, map[string]string{"/network/details": kim})
	model, friends := model.Update(newPostMsg{})
	model = write(answer(model, friends), "@ki")
	if !shows(model, "@kim") {
		t.Fatal("no suggestion for a friend")
	}

	late := friends()
	model, _ = model.Update(auth.LogoutMsg{})
	model = login(model, 2)
	if model = write(model, "@ki"); shows(model, "@kim") {
		t.Error("the next account sees the friends of the last one")
	}

	model, _ = model.Update(late.(router.TargetMsg).Inner)
	if shows(model, "@kim") {
		t.Error("friends that arrive after a logout show for the next account")
	}
}
