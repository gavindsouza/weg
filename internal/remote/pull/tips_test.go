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
	{"TestCloneReplayScenario#1", "2f1eb9508feb8be5ddf869201ccc3776bc5d6c21"},
	{"TestPullAsksTheSiteForEachRow/narrowed_list#1", "0603cebcf947aaa59b1652bd46a0732fc57632cf"},
	{"TestPullAsksTheSiteForEachRow/short_page#1", "94107a9a1074e51d453d9ad43b2f61fa1c0d4656"},
	{"TestPullConfirmsModuleMoves#1", "470469f12ffd1ce796e66230ea20702f288cf9d3"},
	{"TestPullCreditsOnlyDeletionsInWindow#1", "16186b2f269a7553523b6bee502d5219f79c12ae"},
	{"TestPullDecodesVersionValues/code#1", "f4e3ea8d7f4bf3629211678343995c1035dd95fe"},
	{"TestPullDecodesVersionValues/html_and_json#1", "e428abb503728262292d23f653dbc21de7f3c252"},
	{"TestPullDecodesVersionValues/int#1", "fbab5cade1532c36485d4d285ef138d960eb3015"},
	{"TestPullDecodesVersionValues/select#1", "4f1171c3ab3e2f659edd53be76da3683ec33dc9f"},
	{"TestPullDecodesVersionValues/text#1", "11b3ce7b021b09ab9f6f88887e24c85155475457"},
	{"TestPullDecodesVersionValues/unreadable_meta#1", "929b8ce7c60824e1fbb74169e0a8437ada2abd12"},
	{"TestPullDeletedAndRecreatedInWindow#1", "cf141a4e331aaaaed64fe3423ae5149b3e607e99"},
	{"TestPullDeletionStaysInsideExport#1", "85cc6297eb3daefc0d59304cb258dd525cf5508a"},
	{"TestPullKeepsEverythingWithUnknownPushBaseline#1", "25e1e8cd175a16b70b66f4eeea51d198963771e6"},
	{"TestPullKeepsRecordRestoredInWindow/incomplete_fetch#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsRecordRestoredInWindow/short_list#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsRecordRestoredInWindow/short_list_with_baseline#1", "2c2554894f6159aee5e03711bd974a1e9f03d81e"},
	{"TestPullKeepsUnpushedLocalFiles#1", "21fe5be1d15ad8b3d5bf790a02fddc43c5294d35"},
	{"TestPullKeepsUnreadableDocumentWithVersion#1", "8e5a4d7f873921450fe5974c844c131398c9ed84"},
	{"TestPullKeepsWhatTheSiteStillHas#1", "317cfd91c2d71f9486bad6920ca961f53cd0aa36"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=#1", "54f21a8b03e8fba0b7d0c8e09aff215d5601ee0a"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=catalog#1", "adf7f7bc8c481a44deea800f3e1c3c3079d377da"},
	{"TestPullReplaysDeletions/dir=#1", "286300318e166189395af73e3dc23509eafe9b43"},
	{"TestPullReplaysDeletions/dir=catalog#1", "4fbecb150157cf2f4c3335d38032a3f5dc68b9f1"},
	{"TestPullVersionKinds/child_rows#1", "6d6aab7bb941fa4b1c7e4151f219344095951152"},
	{"TestPullVersionKinds/context_keys#1", "981ab4eff8775d49d72c3b0b732a1d2cea260926"},
	{"TestPullVersionKinds/created_and_edited#1", "70c11009e99b7cf7defcbb07a2f0cc12a4c35829"},
	{"TestPullVersionKinds/created_in_window#1", "c7772f5995781b6f4b35ed4324b73fdaf11bfabf"},
	{"TestPullVersionKinds/identical_versions#1", "b03aab9999b62dd3b150b9a2a49fcd5f3f4bf18a"},
	{"TestPullVersionKinds/insert_version#1", "dcd5a45345c4d057919bf66f00b7716bfc5e5a83"},
	{"TestPullVersionKinds/insert_version_clone#1", "cf73d83d062987d227f99568c9bd0cd4b524b7c6"},
	{"TestPullVersionKinds/rename#1", "3abb787c93fb85308035cea9fb3c6e7e8281c4c2"},
	{"TestPullVersionKinds/update#1", "c4cf8cb375676a9db46d4ce65b20253948337c7e"},
	{"TestPullWarnsWhenADeletionTakesLocalWork#1", "ea5dda7d25ffe02bca40ea4fc3130b012e1c68e5"},
	{"TestPullWithoutBaselineKeepsReintroducedDocument#1", "d7d68d15e5c336c12397c0a0539c7902d8f5b4b1"},
	{"TestPullWithoutPushBaseline#1", "23b51100937c555f970f11582344668faae5fb79"},
	{"TestPullWithoutTrashAccess#1", "23fea7d3ac6cff55cdcfb21b37133a155e418b35"},
	{"TestReconstructHistoryPull#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
	{"TestReconstructHistoryPull#2", "4ec7ac59c79587ab66f043cb9f0374558c020b84"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#2", "1788b3da148fafe972ee2f031fe63d0ca64efe87"},
	{"TestReconstructHistoryPullFetchFailure#1", "7350c7c04324a509319ab69bce73e3633592f7b7"},
	{"TestReconstructHistoryPullGitFailure#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
	{"TestReconstructHistoryPullInSubdirectory#1", "75043a2298701e4bb45b0eb0a6ee42e755e55c00"},
	{"TestReconstructHistoryPullKeepsStagedWorkOutOfReplay#1", "eaa26f9b8555bcf61446134eca196e852a786141"},
	{"TestReconstructHistoryPullRefusesEscapingPath#1", "5dabf23df3f66aa962767b2b63b26fa3a7e2b853"},
	{"TestReconstructHistoryPullUnknownTimeZone#1", "0a822d3f62887c74ec23893f6f8ca8539cacb42a"},
	{"TestReplayInterruptAfterEachCommit/n=1#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
	{"TestReplayInterruptAfterEachCommit/n=2#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
	{"TestReplayInterruptAfterEachCommit/n=3#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
	{"TestReplayInterruptAfterEachCommit/n=4#1", "584360e6ebb4f5508fc6d0f81a7a7796febcc771"},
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
	{"TestRule404KeepsWhenTheDocTypeDoesNotList#1", "eb57b5e71ca07d58c6b13a0004b1cafab2250b73"},
	{"TestRule404KeepsWhenTheDocTypeIsAbsent#1", "25e1e8cd175a16b70b66f4eeea51d198963771e6"},
	{"TestRule404RemovesWhenTheDocTypeLists#1", "f4ca2f6a44c2ffb3d874a697347aede4c44d9378"},
	{"TestRule404SkipsADeletionTheDocTypeCannotConfirm#1", "25e1e8cd175a16b70b66f4eeea51d198963771e6"},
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
