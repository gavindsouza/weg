package site

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// slowFirstServer answers every request after the first at once; the first
// one hangs until the client gives up on it.
func slowFirstServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reading the body lets the server notice the client hanging up.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		if calls.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"message": "pong"}`)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func timeoutClient(url string) *Client {
	client := NewClient(url, "k", "s")
	client.HTTPClient.Timeout = 100 * time.Millisecond
	return client
}

func TestRequestRetriesTimedOutGet(t *testing.T) {
	var calls atomic.Int32
	client := timeoutClient(slowFirstServer(t, &calls).URL)

	if err := client.Ping(t.Context()); err != nil {
		t.Fatalf("Ping after one timeout: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("server saw %d requests, want 2", got)
	}
}

func TestRequestDoesNotRetryWithBody(t *testing.T) {
	var calls atomic.Int32
	client := timeoutClient(slowFirstServer(t, &calls).URL)

	if _, err := client.CallMethod(t.Context(), "frappe.ping", nil); err == nil {
		t.Fatal("CallMethod succeeded, want the first attempt's timeout")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("server saw %d requests, want 1 (a request with a body is never re-sent)", got)
	}
}

func TestRequestBackoffEndsOnCancel(t *testing.T) {
	var calls atomic.Int32
	client := timeoutClient(slowFirstServer(t, &calls).URL)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)

	start := time.Now()
	err := client.Ping(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Ping error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Errorf("Ping took %v, want the one-second backoff cut short", elapsed)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("server saw %d requests, want 1", got)
	}
}

func TestRequestCarriesCallerContext(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := NewClient(server.URL, "k", "s").GetDoc(ctx, "User", "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetDoc error = %v, want context.Canceled", err)
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("server saw %d requests, want 0 for a cancelled context", got)
	}
}
