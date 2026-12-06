package history

import (
	"maps"
	"slices"
	"testing"

	"github.com/gavindsouza/weg/internal/remote/site"
	"github.com/gavindsouza/weg/internal/remote/site/sitetest"
)

// The exported Present, Meta and Secrets answer what a fetch's own presence
// check, meta read and Password lookup answer, for a push to use.
func TestExportedSiteReads(t *testing.T) {
	s := sitetest.New(t)
	s.SetMeta("Flow Agent", map[string]sitetest.Field{
		"agent_name": {Type: "Data"}, "api_key": {Type: "Password"},
		"tools": {Type: "Table", Options: "Flow Agent Tool"},
	})
	s.SetMeta("Flow Agent Tool", map[string]sitetest.Field{
		"tool": {Type: "Link", Options: "Flow Tool"}, "token": {Type: "Password"},
	})
	config := site.NewSiteConfig(s.URL(), "acme")
	agent, _ := site.Lookup(site.EntityFlowAgent)
	fetcher := func() *Fetcher { return NewFetcher(site.NewClient(s.URL(), "key", "secret"), config) }

	f := fetcher()
	if present, err := f.Present(t.Context(), agent); !present || err != nil {
		t.Errorf("Present = %v, %v on a site with Flow", present, err)
	}
	meta, ok := f.Meta(t.Context(), "Flow Agent Tool")
	if !ok || meta.Fields["tool"] != (site.Field{Type: "Link", Options: "Flow Tool"}) {
		t.Errorf("Meta(Flow Agent Tool) = %+v, %v", meta, ok)
	}
	if _, ok := f.Meta(t.Context(), "Flow Nothing"); ok {
		t.Error("Meta of a doctype the site lacks reads")
	}
	secrets := f.Secrets(t.Context(), agent)
	if got := slices.Sorted(maps.Keys(secrets)); !slices.Equal(got, []string{"api_key", "tools.token"}) {
		t.Errorf("Secrets = %v", got)
	}

	s.SetDocTypes()
	if present, err := fetcher().Present(t.Context(), agent); present || err != nil {
		t.Errorf("Present = %v, %v on a site without Flow", present, err)
	}
}
