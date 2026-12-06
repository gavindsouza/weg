package history

import (
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
)

func TestInScope(t *testing.T) {
	scoped := site.NewSiteConfig("https://acme.example", "acme")
	scoped.Scope.Modules = []string{"Selling Tools"}
	every := site.NewSiteConfig("https://acme.example", "acme")
	for _, tc := range []struct {
		config *site.SiteConfig
		path   string
		want   bool
	}{
		{scoped, "selling_tools/server_script/a.json", true},
		{scoped, "selling_tools/doctype/book/book.json", true},
		{scoped, "custom/server_script/a.json", false},
		{scoped, "_/server_script/a.json", false},
		{every, "custom/server_script/a.json", true},
		{every, "_/server_script/a.json", true},
		{nil, "custom/server_script/a.json", true},
	} {
		if got := InScope(tc.config, tc.path); got != tc.want {
			t.Errorf("InScope(%v, %s) = %v, want %v", tc.config != nil && len(tc.config.Scope.Modules) > 0,
				tc.path, got, tc.want)
		}
	}
}
