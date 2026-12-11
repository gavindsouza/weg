package site

import "testing"

func TestRegistryEnabled(t *testing.T) {
	cases := []struct {
		et  EntityType
		set func(*EntitySyncSettings)
	}{
		{EntityDocType, func(e *EntitySyncSettings) { e.DocType = true }},
		{EntityCustomField, func(e *EntitySyncSettings) { e.CustomField = true }},
		{EntityPropertySetter, func(e *EntitySyncSettings) { e.PropertySetter = true }},
		{EntityClientScript, func(e *EntitySyncSettings) { e.ClientScript = true }},
		{EntityServerScript, func(e *EntitySyncSettings) { e.ServerScript = true }},
		{EntityReport, func(e *EntitySyncSettings) { e.Report = true }},
		{EntityPrintFormat, func(e *EntitySyncSettings) { e.PrintFormat = true }},
		{EntityWorkflow, func(e *EntitySyncSettings) { e.Workflow = true }},
		{EntityNotification, func(e *EntitySyncSettings) { e.Notification = true }},
		{EntityLetterHead, func(e *EntitySyncSettings) { e.LetterHead = true }},
		{EntityWorkspace, func(e *EntitySyncSettings) { e.Workspace = true }},
		{EntityWebTemplate, func(e *EntitySyncSettings) { e.WebTemplate = true }},
		{EntityNumberCard, func(e *EntitySyncSettings) { e.NumberCard = true }},
		{EntityDashboard, func(e *EntitySyncSettings) { e.Dashboard = true }},
		{EntityDashboardChart, func(e *EntitySyncSettings) { e.DashboardChart = true }},
	}
	for _, c := range cases {
		var only SiteConfig
		c.set(&only.Sync.Entities)
		for _, other := range cases {
			if got, want := Enabled(&only, other.et), other.et == c.et; got != want {
				t.Errorf("with only %s on, Enabled(%s) = %v, want %v", c.et, other.et, got, want)
			}
		}
	}
	if Enabled(&SiteConfig{Sync: SyncSettings{Entities: EntitySyncSettings{DocType: true}}}, "unknown") {
		t.Error("an unknown entity type must not be enabled")
	}
}
