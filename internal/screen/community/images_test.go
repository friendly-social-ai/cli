package community

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi/kitty"
)

// app runs the community screen in a program and sends the URL of each image that loads to loaded.
type app struct {
	model  screen.Model
	loaded chan string
}

func (a app) Init() tea.Cmd { return nil }

func (a app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if target, ok := msg.(router.TargetMsg); ok {
		msg = target.Inner
	}

	if msg, ok := msg.(imageMsg); ok && msg.img != nil {
		a.loaded <- msg.url
	}

	var cmd tea.Cmd
	a.model, cmd = a.model.Update(msg)
	return a, cmd
}

// offline fails every request to the server, so the feed stays empty.
type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

func (a app) View() tea.View { return tea.NewView("") }

// run starts an app without terminal graphics. preview logs in and previews a new post with the images at urls.
func run(t *testing.T) (p *tea.Program, preview func(urls ...string), loaded chan string) {
	t.Helper()
	setCache(t)
	ctx, cancel := context.WithCancel(context.Background())
	loaded = make(chan string, 100)
	client := sdk.NewClient().WithHTTPClient(&http.Client{Transport: offline{}})
	model := New(NewService(client), nil, person.NewFaces(nil, nil), false, 4)
	p = tea.NewProgram(app{model, loaded}, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithWindowSize(100, 40))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.Run()
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	return p, func(urls ...string) {
		p.Send(auth.LoginMsg{User: &sdk.Authorization{Id: sdk.NewUserId(1)}})
		p.Send(newPostMsg{})
		p.Send(ui.FocusMsg{})
		p.Send(tea.PasteMsg{Content: "![](" + strings.Join(urls, ") ![](") + ")"})
		p.Send(previewMsg{})
	}, loaded
}

func wait[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func writeImage(w io.Writer) {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)))
	_, _ = w.Write(b.Bytes())
}

func TestImagesLoadFewAtOnce(t *testing.T) {
	var now, most atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := now.Add(1)
		defer now.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}

		time.Sleep(10 * time.Millisecond)
		writeImage(w)
	}))
	defer server.Close()

	_, preview, loaded := run(t)
	urls := make([]string, 30)
	for i := range urls {
		urls[i] = fmt.Sprintf("%s/%d.png", server.URL, i)
	}

	preview(urls...)
	for range urls {
		wait(t, loaded, "every image")
	}

	if got := most.Load(); got > maxDownloads {
		t.Errorf("%d images loaded at once, want at most %d", got, maxDownloads)
	}
}

func TestLeavingStopsImages(t *testing.T) {
	started := make(chan struct{}, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next.png" {
			writeImage(w)
			return
		}

		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	p, preview, loaded := run(t)
	urls := make([]string, 30)
	for i := range urls {
		urls[i] = fmt.Sprintf("%s/stuck%d.png", server.URL, i)
	}

	preview(urls...)
	for range maxDownloads {
		wait(t, started, "the first downloads")
	}

	p.Send(auth.LogoutMsg{})
	next := server.URL + "/next.png"
	preview(next)
	if got := wait(t, loaded, "the image of the next post"); got != next {
		t.Errorf("loaded %s, want %s", got, next)
	}
}

func TestPicturesFollowResize(t *testing.T) {
	setCache(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeImage(w) }))
	defer server.Close()

	client := sdk.NewClient().WithHTTPClient(&http.Client{Transport: offline{}})
	var model screen.Model = New(NewService(client), ui.ForceGraphics(), person.NewFaces(nil, nil), false, 4)
	model, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 60})
	model, cmd := login(model, 1).Update(OpenMsg{Post: ownPost(7, "![]("+server.URL+")")})
	model = answer(model, cmd)
	cells := func() int { return strings.Count(model.View(), string(kitty.Placeholder)) }
	if cells() == 0 {
		t.Fatal("the picture doesn't show")
	}

	model, _ = model.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	resized := cells()
	// a minute later everything is drawn again
	model, _ = model.Update(screen.MinuteMsg{})
	if want := cells(); resized != want {
		t.Errorf("the picture takes %d cells after a resize, want %d", resized, want)
	}
}
