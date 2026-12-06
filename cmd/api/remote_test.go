package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	remote "github.com/gavindsouza/weg/internal/remote/site"
)

// fakeInvoice serves one Sales Invoice and records the modified each PUT
// carries.
func fakeInvoice(t *testing.T, puts *[]string) *remote.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"name": "INV-001", "status": "Unpaid", "modified": "2026-12-01 10:00:00.000000",
			}})
		case http.MethodPut:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode PUT body: %v", err)
			}
			m, _ := body["modified"].(string)
			*puts = append(*puts, m)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": body})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	return remote.NewClient(server.URL, "k", "s")
}

func TestRemoteUpdateWithoutModifiedUsesTheSitesCurrentValue(t *testing.T) {
	var puts []string
	client := fakeInvoice(t, &puts)

	result, err := remoteUpdate(context.Background(), client, "Sales Invoice", "INV-001",
		map[string]any{"status": "Paid"})
	if err != nil || !result.Success {
		t.Fatalf("update failed: %v %+v", err, result)
	}
	if len(puts) != 1 || puts[0] != "2026-12-01 10:00:00.000000" {
		t.Fatalf("PUT modified values = %q, want the site's current modified", puts)
	}
}

func TestRemoteUpdateKeepsTheModifiedTheUserGave(t *testing.T) {
	var puts []string
	client := fakeInvoice(t, &puts)

	result, err := remoteUpdate(context.Background(), client, "Sales Invoice", "INV-001",
		map[string]any{"status": "Paid", "modified": "2026-11-30 09:00:00.000000"})
	if err != nil || !result.Success {
		t.Fatalf("update failed: %v %+v", err, result)
	}
	if len(puts) != 1 || puts[0] != "2026-11-30 09:00:00.000000" {
		t.Fatalf("PUT modified values = %q, want the payload's modified", puts)
	}
}
