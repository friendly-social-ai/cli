package idle

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const timeout = 200 * time.Millisecond

// slow gives one byte at a time, with a pause before each.
type slow struct {
	left  int
	pause time.Duration
}

func (s *slow) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}

	time.Sleep(s.pause)
	s.left--
	p[0] = 'x'
	return 1, nil
}

func client() *http.Client {
	return &http.Client{Transport: Transport{Base: http.DefaultTransport, Timeout: timeout}}
}

func TestSlowUploadFinishes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(w, r.Body)
	}))
	defer server.Close()

	// takes twice the timeout
	resp, err := client().Post(server.URL, "text/plain", &slow{left: 20, pause: timeout / 10})
	if err != nil {
		t.Fatalf("Post() = %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if got, err := io.ReadAll(resp.Body); err != nil || len(got) != 20 {
		t.Errorf("server got %d bytes, %v, want 20", len(got), err)
	}
}

func TestStalledRequestFails(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/half" {
			_, _ = io.WriteString(w, "half")
			_ = http.NewResponseController(w).Flush()
		}

		<-release
	}))
	defer server.Close()
	defer close(release)

	_, err := client().Post(server.URL, "text/plain", strings.NewReader("x"))
	// the app shows a net.Error as an unreachable server
	var netErr net.Error
	if !errors.Is(err, errIdle) || !errors.As(err, &netErr) {
		t.Errorf("Post() without an answer = %v, want %v as a net.Error", err, errIdle)
	}

	resp, err := client().Get(server.URL + "/half")
	if err != nil {
		t.Fatalf("Get() = %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if _, err := io.ReadAll(resp.Body); !errors.Is(err, errIdle) {
		t.Errorf("reading half an answer = %v, want %v", err, errIdle)
	}
}
