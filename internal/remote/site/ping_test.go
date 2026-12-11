package site

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPingHostSendsTheSiteAsHost(t *testing.T) {
	var hosts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.Host)
		if r.URL.Path != "/api/method/frappe.ping" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Host == "quiet.localhost" {
			_, _ = w.Write([]byte(`{"message": "hello"}`))
			return
		}
		_, _ = w.Write([]byte(`{"message": "pong"}`))
	}))
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")

	if err := PingHost(t.Context(), addr, "one.localhost"); err != nil {
		t.Fatalf("PingHost: %v", err)
	}
	err := PingHost(t.Context(), addr, "quiet.localhost")
	if err == nil || !strings.Contains(err.Error(), "not pong") {
		t.Errorf("an answer other than pong: PingHost = %v, want it refused", err)
	}
	if len(hosts) != 2 || hosts[0] != "one.localhost" || hosts[1] != "quiet.localhost" {
		t.Errorf("Host headers = %q, want the site names", hosts)
	}
}

func TestPingHostFailsWhenNothingListens(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(server.URL, "http://")
	server.Close()
	if err := PingHost(t.Context(), addr, "one.localhost"); err == nil {
		t.Error("PingHost succeeded with nothing listening")
	}
}
