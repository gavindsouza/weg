package env

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPlanJSONHasArraysNotNull(t *testing.T) {
	data, err := json.Marshal(Plan{Bench: "/b", Frappe: "15"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"bench":"/b","frappe":"15","steps":[],"kept":[],"version_change":null}`
	if string(data) != want {
		t.Errorf("JSON = %s, want %s", data, want)
	}
}

func TestEmptyPlanRendersNothing(t *testing.T) {
	var buf bytes.Buffer
	if err := (Plan{Bench: "/b", Frappe: "15"}).RenderText(&buf, false); err != nil || buf.Len() != 0 {
		t.Errorf("RenderText = %q, %v", buf.String(), err)
	}
}

func TestKeptAloneIsNotWork(t *testing.T) {
	p := Plan{Kept: []Kept{{Kind: KeptSite, Name: "old", Command: "weg site drop old"}}}
	if !p.Empty() {
		t.Error("a plan with only kept entries is not empty")
	}
	var buf bytes.Buffer
	if err := p.RenderText(&buf, false); err != nil {
		t.Fatal(err)
	}
	if want := "Kept (sync never drops these):\n  ! old: weg site drop old\n"; buf.String() != want {
		t.Errorf("text = %q, want %q", buf.String(), want)
	}
}

func TestOnlyDatabaseSiteStepsNeedTheDatabase(t *testing.T) {
	for k, want := range map[Kind]bool{
		KindLayout: false, KindDevbox: false, KindServiceConfig: false, KindCompose: false,
		KindCommonConfig: false, KindFetchApp: false, KindSwitchApp: false, KindUpdateApp: false, KindAppsTxt: false,
		KindPythonEnv: false, KindPythonInstall: false, KindNodeInstall: false, KindBuild: false,
		KindStartDB: false, KindMigrate: true, KindNewSite: true, KindSiteConfig: false, KindInstallApps: true,
		KindStopAppServices: false, KindBackup: true, KindSwitch: false, KindNode: false,
		KindCheckServices: false, KindStart: false,
		KindSwitchBack: false, KindRemoveFlowServer: false, KindAwaitRestore: false,
	} {
		if k.needsDB() != want {
			t.Errorf("%s.needsDB() = %v", k, !want)
		}
	}
}
