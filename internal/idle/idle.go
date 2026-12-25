// Package idle stops requests that make no progress.
package idle

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// errIdle is why Transport stopped a request.
var errIdle = errors.New("the connection made no progress")

// Transport is http.RoundTripper that stops a request once it sends and receives nothing for Timeout. A slow upload
// takes as long as it needs, which Timeout of http.Client doesn't allow.
type Transport struct {
	Base    http.RoundTripper
	Timeout time.Duration
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(t.Timeout, func() { cancel(errIdle) })
	stop := func() {
		timer.Stop()
		cancel(nil)
	}

	progress := func() { timer.Reset(t.Timeout) }
	req = req.WithContext(ctx)
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = body{ReadCloser: req.Body, progress: progress}
	}

	resp, err := t.Base.RoundTrip(req)
	if err != nil {
		stop()
		return nil, err
	}

	progress()
	resp.Body = body{ReadCloser: resp.Body, progress: progress, closed: stop}
	return resp, nil
}

// body calls progress when it reads something, and closed when it closes.
type body struct {
	io.ReadCloser
	progress, closed func()
}

func (b body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.progress()
	}

	return n, err
}

func (b body) Close() error {
	if b.closed != nil {
		b.closed()
	}

	return b.ReadCloser.Close()
}
