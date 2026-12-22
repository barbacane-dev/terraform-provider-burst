package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExpandPath(t *testing.T) {
	got, err := ExpandPath("/api/channels/{channelId}/members/{userId}", map[string]string{"channelId": "ch_1", "userId": "a/b c"})
	if err != nil || got != "/api/channels/ch_1/members/a%2Fb%20c" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ExpandPath("/api/channels/{channelId}", map[string]string{}); err == nil {
		t.Fatal("a missing parameter must fail")
	}
}

func TestDoAuthenticatesAndReportsProblems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer burst_secret" || r.Header.Get("User-Agent") != "test/1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/base/api/ok":
			_, _ = io.WriteString(w, `{"n": 12345678901234}`)
		case "/base/api/empty":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"title":"Conflict","status":409,"detail":"Channel slug already exists"}`)
		}
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL + "/base/", Credential: "burst_secret", UserAgent: "test/1"})
	if err != nil {
		t.Fatal(err)
	}
	obj, err := c.Do(context.Background(), http.MethodGet, "/api/ok", nil)
	if err != nil || obj["n"] == nil || obj["n"].(interface{ String() string }).String() != "12345678901234" {
		t.Fatalf("obj = %v, err = %v", obj, err)
	}
	if obj, err := c.Do(context.Background(), http.MethodDelete, "/api/empty", nil); err != nil || obj != nil {
		t.Fatalf("empty: %v, %v", obj, err)
	}
	_, err = c.Do(context.Background(), http.MethodPost, "/api/conflict", map[string]any{"slug": "x"})
	if err == nil || !strings.Contains(err.Error(), "POST /api/conflict: 409 Conflict: Channel slug already exists") || IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestRetriesRateLimitedRequests(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if string(body) != `{"name":"x"}` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"id":"ch_1"}`)
	}))
	defer srv.Close()

	c, err := New(Config{URL: srv.URL, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	obj, err := c.Do(context.Background(), http.MethodPost, "/api/channels", map[string]any{"name": "x"})
	if err != nil || obj["id"] != "ch_1" || calls.Load() != 3 {
		t.Fatalf("obj = %v, err = %v, calls = %d", obj, err, calls.Load())
	}

	calls.Store(0)
	c, _ = New(Config{URL: srv.URL, MaxRetries: 1})
	if _, err := c.Do(context.Background(), http.MethodPost, "/api/channels", map[string]any{"name": "x"}); err == nil {
		t.Fatal("expected the 429 once retries run out")
	}
}

func TestRetryAfter(t *testing.T) {
	if got := retryAfter("7", 0, time.Minute); got != 7*time.Second {
		t.Errorf("seconds: %v", got)
	}
	if got := retryAfter("", 2, time.Minute); got != 4*time.Second {
		t.Errorf("backoff: %v", got)
	}
	if got := retryAfter("600", 0, time.Minute); got != time.Minute {
		t.Errorf("cap: %v", got)
	}
}

func TestNewRejectsBadURLs(t *testing.T) {
	for _, u := range []string{"chat.example.com", "ftp://chat.example.com", "https://"} {
		if _, err := New(Config{URL: u}); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
}
