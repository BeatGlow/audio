package hls

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakeNet is an in-memory Fetch. A resource is bytes, or a function of the
// number of earlier fetches of that URI, for playlists that change.
type fakeNet struct {
	mu    sync.Mutex
	files map[string][]byte
	dyn   map[string]func(n int) string
	calls map[string]int
	log   []fetchCall
	fail  map[string]error // returned once, then cleared
	open  int              // bodies not yet closed
}

type fetchCall struct {
	URI            string
	Offset, Length int64
}

func newNet() *fakeNet {
	return &fakeNet{
		files: map[string][]byte{},
		dyn:   map[string]func(int) string{},
		calls: map[string]int{},
		fail:  map[string]error{},
	}
}

func (f *fakeNet) put(uri, body string) { f.files[uri] = []byte(body) }

func (f *fakeNet) fetch(_ context.Context, uri string, off, length int64) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fetchCall{uri, off, length})
	if err := f.fail[uri]; err != nil {
		delete(f.fail, uri)
		return nil, err
	}
	n := f.calls[uri]
	f.calls[uri]++
	var data []byte
	if d, ok := f.dyn[uri]; ok {
		data = []byte(d(n))
	} else if d, ok := f.files[uri]; ok {
		data = d
	} else {
		return nil, fmt.Errorf("fake: %s: not found", uri)
	}
	if length >= 0 {
		if off+length > int64(len(data)) {
			return nil, fmt.Errorf("fake: range %d+%d beyond %d", off, length, len(data))
		}
		data = data[off : off+length]
	}
	f.open++
	return &trackedBody{Reader: bytes.NewReader(data), net: f}, nil
}

func (f *fakeNet) openBodies() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open
}

type trackedBody struct {
	*bytes.Reader
	net  *fakeNet
	done bool
}

func (b *trackedBody) Close() error {
	b.net.mu.Lock()
	defer b.net.mu.Unlock()
	if !b.done {
		b.done = true
		b.net.open--
	}
	return nil
}

// fakeClock advances only when something sleeps or the test says so.
type fakeClock struct {
	t      time.Time
	sleeps []time.Duration
}

func newClock() *fakeClock { return &fakeClock{t: time.Unix(1_700_000_000, 0)} }

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.sleeps = append(c.sleeps, d)
	c.t = c.t.Add(d)
	return nil
}

func (c *fakeClock) opts(f *fakeNet) Options {
	return Options{Fetch: f.fetch, Now: c.Now, Sleep: c.Sleep}
}

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func drain(t testing.TB, rc io.ReadCloser) string {
	t.Helper()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	return string(b)
}
