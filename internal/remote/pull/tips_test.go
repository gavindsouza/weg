/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"strconv"
	"testing"
)

// pinnedTips is the commit each history scenario's pull leaves HEAD at,
// by test name and the pull's ordinal in the test. Both replay writers
// reached these tips; a changed tip means a changed tree, parent, author,
// date or message somewhere in the chain. It is a list of pairs rather than
// a map literal because gosec reads a test named for crediting as a
// credential.
var pinnedTips = []struct{ pull, tip string }{
	{"TestCloneReplayBothWriters#1", "eff2ce1d978da71eb3660d8bde58230fdd9619c0"},
	{"TestPullAsksTheSiteForEachRow/narrowed_list#1", "0603cebcf947aaa59b1652bd46a0732fc57632cf"},
	{"TestPullAsksTheSiteForEachRow/short_page#1", "94107a9a1074e51d453d9ad43b2f61fa1c0d4656"},
	{"TestPullConfirmsModuleMoves#1", "470469f12ffd1ce796e66230ea20702f288cf9d3"},
	{"TestPullCreditsOnlyDeletionsInWindow#1", "16186b2f269a7553523b6bee502d5219f79c12ae"},
	{"TestPullDeletedAndRecreatedInWindow#1", "cf141a4e331aaaaed64fe3423ae5149b3e607e99"},
	{"TestPullDeletionStaysInsideExport#1", "85cc6297eb3daefc0d59304cb258dd525cf5508a"},
	{"TestPullKeepsEverythingWithUnknownPushBaseline#1", "25e1e8cd175a16b70b66f4eeea51d198963771e6"},
	{"TestPullKeepsRecordRestoredInWindow/incomplete_fetch#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsRecordRestoredInWindow/short_list#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsRecordRestoredInWindow/short_list_with_baseline#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsUnpushedLocalFiles#1", "eedb084a21a36f964a7df15d3e561761f6bf6ebf"},
	{"TestPullKeepsUnreadableDocumentWithVersion#1", "8e5a4d7f873921450fe5974c844c131398c9ed84"},
	{"TestPullKeepsWhatTheSiteStillHas#1", "317cfd91c2d71f9486bad6920ca961f53cd0aa36"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=#1", "54f21a8b03e8fba0b7d0c8e09aff215d5601ee0a"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=catalog#1", "adf7f7bc8c481a44deea800f3e1c3c3079d377da"},
	{"TestPullReplaysDeletions/dir=#1", "286300318e166189395af73e3dc23509eafe9b43"},
	{"TestPullReplaysDeletions/dir=catalog#1", "4fbecb150157cf2f4c3335d38032a3f5dc68b9f1"},
	{"TestPullWarnsWhenADeletionTakesLocalWork#1", "f156c65f965f3dcdd2fba0a1bae79e9712988f4d"},
	{"TestPullWithoutBaselineKeepsReintroducedDocument#1", "d7d68d15e5c336c12397c0a0539c7902d8f5b4b1"},
	{"TestPullWithoutPushBaseline#1", "23b51100937c555f970f11582344668faae5fb79"},
	{"TestPullWithoutTrashAccess#1", "23fea7d3ac6cff55cdcfb21b37133a155e418b35"},
	{"TestReconstructHistoryPull#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
	{"TestReconstructHistoryPull#2", "4ec7ac59c79587ab66f043cb9f0374558c020b84"},
	{"TestReconstructHistoryPullFetchFailure#1", "7350c7c04324a509319ab69bce73e3633592f7b7"},
	{"TestReconstructHistoryPullGitFailure#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
	{"TestReconstructHistoryPullInSubdirectory#1", "75043a2298701e4bb45b0eb0a6ee42e755e55c00"},
	{"TestReconstructHistoryPullKeepsStagedWorkOutOfReplay#1", "2fb8f9a662b7f36cd2de61ec745840b24dad0832"},
	{"TestReconstructHistoryPullRefusesEscapingPath#1", "5dabf23df3f66aa962767b2b63b26fa3a7e2b853"},
	{"TestReconstructHistoryPullRollsBackPartialReplay#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
	{"TestReconstructHistoryPullRollsBackPartialReplay#2", "1788b3da148fafe972ee2f031fe63d0ca64efe87"},
	{"TestReconstructHistoryPullUnknownTimeZone#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
}

// pullOrdinals counts the pulls each running test has checked.
var pullOrdinals = map[*testing.T]int{}

// checkPinnedTip fails the test when head is not the tip pinned for this
// pull of the test.
func checkPinnedTip(t *testing.T, head string) {
	t.Helper()
	n, seen := pullOrdinals[t]
	if !seen {
		t.Cleanup(func() { delete(pullOrdinals, t) })
	}
	n++
	pullOrdinals[t] = n
	key := t.Name() + "#" + strconv.Itoa(n)
	want, ok := pinnedTip(key)
	switch {
	case !ok:
		t.Errorf("add %q: %q", key, head)
	case head != want:
		t.Errorf("%s: HEAD is %s, pinned %s", key, head, want)
	}
}

// pinnedTip returns the tip pinned for the pull named key.
func pinnedTip(key string) (string, bool) {
	for _, p := range pinnedTips {
		if p.pull == key {
			return p.tip, true
		}
	}
	return "", false
}
