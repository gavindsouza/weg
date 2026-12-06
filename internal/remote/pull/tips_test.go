/*
Copyright © 2025 Gavin <me@gavv.in>
*/
package pull

import (
	"strconv"
	"testing"
)

// pinnedTips is the commit each history scenario's pull, or each writer
// scenario's replay, leaves HEAD at, by test name and the pull's ordinal in
// the test. A changed tip means a changed tree, parent, author,
// date or message somewhere in the chain. It is a list of pairs rather than
// a map literal because gosec reads a test named for crediting as a
// credential.
var pinnedTips = []struct{ pull, tip string }{
	{"TestCloneReplayScenario#1", "e2f87fb0e27cef18ecced4fa80dc4be8af819d34"},
	{"TestPullAsksTheSiteForEachRow/narrowed_list#1", "18786d13fb27051e3934b3874a774ef6e4a1c828"},
	{"TestPullAsksTheSiteForEachRow/short_page#1", "0acbc1f927f6a981354640cb575dd6dc89d4111e"},
	{"TestPullConfirmsModuleMoves#1", "1841b453b1299f030267ec3c50a52a4c3e842dbe"},
	{"TestPullCreditsOnlyDeletionsInWindow#1", "dcfee7b29f7df4be5123a42be6b74ae9a0b81bb9"},
	{"TestPullDecodesVersionValues/code#1", "aad2095e1e30c7918b7b0b282c8894f41d124a7b"},
	{"TestPullDecodesVersionValues/html_and_json#1", "a359e1af08594109ecfc68a022804fcadec61464"},
	{"TestPullDecodesVersionValues/int#1", "c947e542e9582598dcd8badeeb435e4d8558af39"},
	{"TestPullDecodesVersionValues/select#1", "6b41af4086110b5dd26c541e0382ac7d4650eb93"},
	{"TestPullDecodesVersionValues/text#1", "dec09cb90e0f9e603f37010c3ca099920c0061ee"},
	{"TestPullDecodesVersionValues/unreadable_meta#1", "e69fc947c1e5f373228973a0658efa9d5d1b300f"},
	{"TestPullDeletedAndRecreatedInWindow#1", "9d527db7e8c6304f05ff1e82052053b153707449"},
	{"TestPullDeletionStaysInsideExport#1", "73dc464001feda74a23978484e0fb242578bba15"},
	{"TestPullKeepsEverythingWithUnknownPushBaseline#1", "8f7a463cb89007d28a7a0f750ee0a44f52b4f497"},
	{"TestPullKeepsRecordRestoredInWindow/incomplete_fetch#1", "346004df30d95f508a7c7276f3570c38380e0e6f"},
	{"TestPullKeepsRecordRestoredInWindow/short_list#1", "346004df30d95f508a7c7276f3570c38380e0e6f"},
	{"TestPullKeepsRecordRestoredInWindow/short_list_with_baseline#1", "346004df30d95f508a7c7276f3570c38380e0e6f"},
	{"TestPullKeepsUnpushedLocalFiles#1", "acd6cecc6cd9a3b1cf199f737f3fee2e806cc324"},
	{"TestPullKeepsUnreadableDocumentWithVersion#1", "4ac87f3e3e4af8ba1cb415e2e56f5e57f3b786b4"},
	{"TestPullKeepsWhatTheSiteStillHas#1", "0a6e439d2df6f625dd5829a26086332106fe5337"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=#1", "7bb342a14d5b0659063ccbe98dc02051a7ee2bfa"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=catalog#1", "dd4a8e66af095b46335c1362f994b8efa38615ef"},
	{"TestPullReplaysDeletions/dir=#1", "f84d1bc90d85784b07a275ffed77ea1e21eff521"},
	{"TestPullReplaysDeletions/dir=catalog#1", "da935215e0c6d6ec03d6dd288426413d79e4a986"},
	{"TestPullVersionKinds/child_rows#1", "ce96656a35a6f98ad50b5bbb90ab2cf381cfe4d7"},
	{"TestPullVersionKinds/context_keys#1", "6b847b123f56cf38f839a3349794917c77d69623"},
	{"TestPullVersionKinds/created_and_edited#1", "d787489c37e2f6e8cd7a04a0d50a4801cfd00dcc"},
	{"TestPullVersionKinds/created_in_window#1", "d4ad5993c728e3d1f6f9f354b378fdfe9b02af1b"},
	{"TestPullVersionKinds/identical_versions#1", "8d5be5b7fe0d48359162dd1ef06f763373414255"},
	{"TestPullVersionKinds/insert_version#1", "d27568e1e585d74bee52d174ae695ca559488ef8"},
	{"TestPullVersionKinds/insert_version_clone#1", "7903e7563327ddebd20f2279c0a5c72affeb8101"},
	{"TestPullVersionKinds/rename#1", "63d7bbe5b2c3ee91ada0745d742b8b4bf5247c95"},
	{"TestPullVersionKinds/update#1", "ff75888a37ee17edea0429b8ad4e7a64ac06a7d9"},
	{"TestPullWarnsWhenADeletionTakesLocalWork#1", "c056e60cec1a565fc71131dec242d2e19ee73258"},
	{"TestPullWithoutBaselineKeepsReintroducedDocument#1", "dde2f56f7125783c2e2087aa5ec71f274e05f624"},
	{"TestPullWithoutPushBaseline#1", "c75af86178cefb6d5e64b5c3e363e27c1bde4a16"},
	{"TestPullWithoutTrashAccess#1", "6e37f0ce164a578dbe0c68673c4085bd1b79eb0c"},
	{"TestReconstructHistoryPull#1", "186c90141ae0c51e85ba47ec8a9edf6f0893d2b8"},
	{"TestReconstructHistoryPull#2", "56fe03a994b43211903b2d7b817cdc9c2b933d93"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#1", "c3674c6e5f3e2b3880419d99811ea4ddff5304cd"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#2", "95e59e7c6aa5c749a1c7928bf3f613919453eca9"},
	{"TestReconstructHistoryPullFetchFailure#1", "73dc92d7c5aa3305f143e9a5371026122f4c0d82"},
	{"TestReconstructHistoryPullGitFailure#1", "c3674c6e5f3e2b3880419d99811ea4ddff5304cd"},
	{"TestReconstructHistoryPullInSubdirectory#1", "f42a0128a4dfc2bc5fa67bd8ff361498750ecc10"},
	{"TestReconstructHistoryPullKeepsStagedWorkOutOfReplay#1", "0064d46d0e51e7a9e60dcc445ecd354bd37727dc"},
	{"TestReconstructHistoryPullRefusesEscapingPath#1", "2d8ca439a8d49082fd073cb742fd2020aa55ae1f"},
	{"TestReconstructHistoryPullUnknownTimeZone#1", "c3674c6e5f3e2b3880419d99811ea4ddff5304cd"},
	{"TestReplayInterruptAfterEachCommit/n=1#1", "186c90141ae0c51e85ba47ec8a9edf6f0893d2b8"},
	{"TestReplayInterruptAfterEachCommit/n=2#1", "186c90141ae0c51e85ba47ec8a9edf6f0893d2b8"},
	{"TestReplayInterruptAfterEachCommit/n=3#1", "186c90141ae0c51e85ba47ec8a9edf6f0893d2b8"},
	{"TestReplayInterruptAfterEachCommit/n=4#1", "186c90141ae0c51e85ba47ec8a9edf6f0893d2b8"},
	{"TestReplayWriterScenarios/authors#1", "0eb4c39e65cca099c275de630ca0291b64443f57"},
	{"TestReplayWriterScenarios/awkward_paths#1", "d7fd8b60f019c29bd85f45a942db72f20d533987"},
	{"TestReplayWriterScenarios/dates#1", "782655c6e2a0142c3c3358297ae83a09a83e7dca"},
	{"TestReplayWriterScenarios/delete#1", "fe48e895774bfa5bd94f459ef2b09d4f46e71a36"},
	{"TestReplayWriterScenarios/delete_missing#1", "7975e2dca2941021ca18d52b857dc46046d702f8"},
	{"TestReplayWriterScenarios/delete_then_re-add#1", "fd359362cedfddc95f6b05dd2a961a8eec783a9f"},
	{"TestReplayWriterScenarios/detached_head#1", "4dd1e14b68e0d2ad7b59b7622ef158b1866fff1b"},
	{"TestReplayWriterScenarios/directory_to_file_and_back#1", "3946c3cffb283e3e7f54a9adc4d64529eec5413f"},
	{"TestReplayWriterScenarios/empty_changes#1", "5b390ee06e60a3c0b9582d9c8d39b9fe6999b51c"},
	{"TestReplayWriterScenarios/file_to_directory_across_commits#1", "2055fe15a990873695e1c94afb092261d852e238"},
	{"TestReplayWriterScenarios/file_to_directory_and_back#1", "a6a8e8d0f24129196235e0fbfb3afaebb9b1cbda"},
	{"TestReplayWriterScenarios/messages#1", "158c82469e4b1653969ede8f341ec4771fefb0f4"},
	{"TestReplayWriterScenarios/messages_latin1#1", "cb76f6bfb18079e7ea74a6c86d3b9d764c44aca9"},
	{"TestReplayWriterScenarios/messages_strip#1", "0b093e5c892e4e52aae914030fc2035b3d28d652"},
	{"TestReplayWriterScenarios/messages_verbatim#1", "db70f1f770404d2084bbca9ae12b9c3c0af08626"},
	{"TestReplayWriterScenarios/modes#1", "389d1cbf3f74557903be8056b517803c8fd3b0de"},
	{"TestReplayWriterScenarios/modes_without_filemode#1", "ea208e0dd420daf2fda36c1382d278274931a7c9"},
	{"TestReplayWriterScenarios/rename#1", "748ca076b367ebb15ba7c8d8387ba1533b06042c"},
	{"TestReplayWriterScenarios/subdirectory#1", "71d6e324b36b14c825a1b7271a7084c13cd4b85f"},
	{"TestReplayWriterScenarios/three_commits_deep#1", "f2e2eb1530d118aeaab20052142529cb8eeb53dc"},
	{"TestReplayWriterScenarios/unborn#1", "6062b947926fbc9b292be5c1211562555e46ef6d"},
	{"TestReplayWriterScenarios/user_state#1", "75e921b4a990a283db60a45292a59c1a228f12e8"},
	{"TestRule404KeepsWhenTheDocTypeDoesNotList#1", "9355b6243d727d556b57db3e1c764bd548560c15"},
	{"TestRule404KeepsWhenTheDocTypeIsAbsent#1", "8f7a463cb89007d28a7a0f750ee0a44f52b4f497"},
	{"TestRule404RemovesWhenTheDocTypeLists#1", "fc823876a1dd0a26ee53da3f0e2405de997300d3"},
	{"TestRule404SkipsADeletionTheDocTypeCannotConfirm#1", "8f7a463cb89007d28a7a0f750ee0a44f52b4f497"},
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
