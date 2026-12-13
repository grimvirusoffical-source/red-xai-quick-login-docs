package quicklaunch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "ra_sk_test_THISISNOTAREALKEYTHISISNOTAREALKEY0000"

func TestNewClientURLRules(t *testing.T) {
	bad := []string{"http://example.com", "http://10.0.0.5:8080", "ftp://x", "notaurl", "", "http://"}
	for _, u := range bad {
		if _, err := NewClient(u, testKey, false); err == nil {
			t.Errorf("accepted %q", u)
		}
	}
	good := []string{"https://example.com", "http://127.0.0.1:9", "http://localhost:9", "http://[::1]:9"}
	for _, u := range good {
		if _, err := NewClient(u, testKey, false); err != nil {
			t.Errorf("rejected %q: %v", u, err)
		}
	}
	if _, err := NewClient("http://example.com", testKey, true); err != nil {
		t.Error("insecure override not honoured")
	}
	if _, err := NewClient("https://example.com", "", false); err == nil {
		t.Error("empty key accepted")
	}
}

func TestClientSendsKeyOnlyInHeaderAndRefusesRedirects(t *testing.T) {
	var sawOther int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sawOther, 1)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Error("missing bearer")
		}
		if strings.Contains(r.URL.String(), testKey) {
			t.Error("key in URL")
		}
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, testKey, false)
	_, err := c.Context(context.Background())
	var se *ServerError
	if !errors.As(err, &se) || se.Status != http.StatusFound {
		t.Fatalf("redirect was not refused: %v", err)
	}
	if atomic.LoadInt32(&sawOther) != 0 {
		t.Fatal("followed a redirect to another host")
	}
}

func TestClientErrorsDoNotLeakKey(t *testing.T) {
	c, _ := NewClient("http://127.0.0.1:1", testKey, false)
	_, err := c.Context(context.Background())
	if err == nil {
		t.Fatal("expected a connection error")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("key in error")
	}
	if got := redactErr(errors.New("dial "+testKey+" failed"), testKey); strings.Contains(got.Error(), testKey) || !strings.Contains(got.Error(), "[key]") {
		t.Fatal(got)
	}
	// server error bodies are bounded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, strings.Repeat("x", 5000), 400)
	}))
	defer srv.Close()
	c, _ = NewClient(srv.URL, testKey, false)
	_, err = c.Context(context.Background())
	var se *ServerError
	if !errors.As(err, &se) || len(se.Message) > 300 || se.Code != "http_error" {
		t.Fatalf("%v", err)
	}
}

func TestRetryPolicy(t *testing.T) {
	c, _ := NewClient("https://example.com", testKey, false)
	var slept []time.Duration
	c.Sleep = func(d time.Duration) { slept = append(slept, d) }

	// 5xx then success: retried with doubling backoff
	n := 0
	err := c.retry(context.Background(), 5, func() error {
		n++
		if n < 4 {
			return &ServerError{Status: 503}
		}
		return nil
	})
	if err != nil || n != 4 || len(slept) != 3 || slept[1] != 2*slept[0] || slept[2] != 2*slept[1] {
		t.Fatalf("err=%v n=%d slept=%v", err, n, slept)
	}

	// 4xx is final, no sleep
	slept, n = nil, 0
	err = c.retry(context.Background(), 5, func() error { n++; return &ServerError{Status: 403, Code: "forbidden"} })
	if err == nil || n != 1 || len(slept) != 0 {
		t.Fatalf("4xx retried: n=%d", n)
	}

	// 429 honours Retry-After
	slept, n = nil, 0
	_ = c.retry(context.Background(), 1, func() error { n++; return &ServerError{Status: 429, RetryAfter: 7 * time.Second} })
	if n != 2 || len(slept) != 1 || slept[0] != 7*time.Second {
		t.Fatalf("n=%d slept=%v", n, slept)
	}

	// gives up after the limit with the last error
	slept, n = nil, 0
	err = c.retry(context.Background(), 2, func() error { n++; return errors.New("net down") })
	if err == nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}

	// cancelled context stops retrying
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	slept, n = nil, 0
	_ = c.retry(ctx, 5, func() error { n++; return errors.New("x") })
	if n != 1 || len(slept) != 0 {
		t.Fatalf("kept retrying after cancel: n=%d", n)
	}
}

func TestChunkLen(t *testing.T) {
	i := &UploadInfo{Size: 10, ChunkSize: 4, Chunks: 3}
	if chunkLen(i, 0) != 4 || chunkLen(i, 1) != 4 || chunkLen(i, 2) != 2 {
		t.Fatal("chunk lengths")
	}
	i = &UploadInfo{Size: 8, ChunkSize: 4, Chunks: 2}
	if chunkLen(i, 1) != 4 {
		t.Fatal("exact multiple")
	}
}
