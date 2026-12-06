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
	{"TestCloneReplayScenario#1", "af5a29cb1b8c369eae4387046ee8c07621d05568"},
	{"TestPullAsksTheSiteForEachRow/narrowed_list#1", "44dfcf50d7fb45155cf7c9762204662057e50356"},
	{"TestPullAsksTheSiteForEachRow/short_page#1", "b092a586f42ec90c085c29dbf652695a4a0a731c"},
	{"TestPullConfirmsModuleMoves#1", "ad9ea73eb0a6938eb33890173ad488a461e2c844"},
	{"TestPullCreditsOnlyDeletionsInWindow#1", "262816a04a6b3b5ecfee1a2e4ac57e59d66d441f"},
	{"TestPullDecodesVersionValues/code#1", "8e2d72693a735214990468c12306ec46c729df81"},
	{"TestPullDecodesVersionValues/html_and_json#1", "b9306c621c5b2b1b4c4688b036f9df2cc8b6d174"},
	{"TestPullDecodesVersionValues/int#1", "a2e0932b4b1f406ce16c69cadc3deb1d06c63e63"},
	{"TestPullDecodesVersionValues/select#1", "3ca45f82d608839c3ee68b1cabc4c4ec2cfd1847"},
	{"TestPullDecodesVersionValues/text#1", "917a3697ab4e0a89253645f9955ce51c1f2c74be"},
	{"TestPullDecodesVersionValues/unreadable_meta#1", "2d8915d9db6e7150e05f90e6f8d3e92ad48e257b"},
	{"TestPullDeletedAndRecreatedInWindow#1", "b5e60fc483b24094eef84152c6ee426420eab66f"},
	{"TestPullDeletionStaysInsideExport#1", "cc545b7d873c1bae0390a7469b665f737e90d704"},
	{"TestPullKeepsEverythingWithUnknownPushBaseline#1", "0b03ba9301c2935119175b6897e73ec7a70a2d79"},
	{"TestPullKeepsRecordRestoredInWindow/incomplete_fetch#1", "7ae0a15f17dd44cc33e1d7ed5ddc21cd84687b4d"},
	{"TestPullKeepsRecordRestoredInWindow/short_list#1", "7ae0a15f17dd44cc33e1d7ed5ddc21cd84687b4d"},
	{"TestPullKeepsRecordRestoredInWindow/short_list_with_baseline#1", "7ae0a15f17dd44cc33e1d7ed5ddc21cd84687b4d"},
	{"TestPullKeepsUnpushedLocalFiles#1", "4e7aee5aaa619268a6a98dab3ecd636004f41cc1"},
	{"TestPullKeepsUnreadableDocumentWithVersion#1", "e8d84a16a3ab7b53d6e85568b7039c6e67ff87b2"},
	{"TestPullKeepsWhatTheSiteStillHas#1", "880c5361f9506da863d0feaaceacba4990c7f643"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=#1", "f341160dcb2bdc38c7d3801e3963e02b2631d3f5"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=catalog#1", "8f4e1d5b54421a903b22e1bea64e2b23a7be3586"},
	{"TestPullReplaysDeletions/dir=#1", "ef4a754b0eca2fb5538e4c5a32fcd279c48e5924"},
	{"TestPullReplaysDeletions/dir=catalog#1", "8d0e3ebbeb55b0ceb21c8ce246565b6dba416518"},
	{"TestPullVersionKinds/child_rows#1", "89eb705216d61ae182b34b78c19b9dac7dc5d9f9"},
	{"TestPullVersionKinds/context_keys#1", "6862a7ab5427411772d32b3aea1d434f75e21232"},
	{"TestPullVersionKinds/created_and_edited#1", "7af299c5a12c33a772afb761c58f7d710135328e"},
	{"TestPullVersionKinds/created_in_window#1", "c15c8a5c36cb78f0afa5a203a7aac9b49e5068a3"},
	{"TestPullVersionKinds/identical_versions#1", "1777378d55d8b87304ab20fa781ee377da3c589a"},
	{"TestPullVersionKinds/insert_version#1", "e72e025499b7bfd0564eca8e08832c45a6393376"},
	{"TestPullVersionKinds/insert_version_clone#1", "95ecb9b88b337c974ca102b1152359125c009d12"},
	{"TestPullVersionKinds/rename#1", "0569e19786954e100f9cd04f5c1ee4be732e8313"},
	{"TestPullVersionKinds/update#1", "d470b7933ce0dc98f3a36ba425c9ecbac352c38c"},
	{"TestPullWarnsWhenADeletionTakesLocalWork#1", "a3906f8953f56dd92a5e2c939432c643009489a2"},
	{"TestPullWithoutBaselineKeepsReintroducedDocument#1", "ca41cd6af428953a79cd2361d043477b80965bbf"},
	{"TestPullWithoutPushBaseline#1", "f54e8558d3e03595291209dada5259f3059e545b"},
	{"TestPullWithoutTrashAccess#1", "fae23645b754882da2d2e56019d2b76db7ed492c"},
	{"TestReconstructHistoryPull#1", "925cd700272a73e7a69aaa57b1c3ce3ed0b0a878"},
	{"TestReconstructHistoryPull#2", "8fd71ca6914d0102348ede2b54bac6ac3277916b"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#1", "85821bffea78a4340b9caced5c1d5319605fad90"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#2", "f96c5acb88622b35b79a92310f4d2be31e19f7bb"},
	{"TestReconstructHistoryPullFetchFailure#1", "fcdefbd7a6da2f3dec2ae6ba9de9772f557e211d"},
	{"TestReconstructHistoryPullGitFailure#1", "85821bffea78a4340b9caced5c1d5319605fad90"},
	{"TestReconstructHistoryPullInSubdirectory#1", "cc7d25da6f9fcf3867fc6c545cb35338c838b91e"},
	{"TestReconstructHistoryPullKeepsStagedWorkOutOfReplay#1", "79a73ca9af977415268d2428c90cf00d825c6971"},
	{"TestReconstructHistoryPullRefusesEscapingPath#1", "a60160ea76a5f8a179c21e6d150f94dafb440b19"},
	{"TestReconstructHistoryPullUnknownTimeZone#1", "85821bffea78a4340b9caced5c1d5319605fad90"},
	{"TestReplayInterruptAfterEachCommit/n=1#1", "925cd700272a73e7a69aaa57b1c3ce3ed0b0a878"},
	{"TestReplayInterruptAfterEachCommit/n=2#1", "925cd700272a73e7a69aaa57b1c3ce3ed0b0a878"},
	{"TestReplayInterruptAfterEachCommit/n=3#1", "925cd700272a73e7a69aaa57b1c3ce3ed0b0a878"},
	{"TestReplayInterruptAfterEachCommit/n=4#1", "925cd700272a73e7a69aaa57b1c3ce3ed0b0a878"},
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
	{"TestRule404KeepsWhenTheDocTypeDoesNotList#1", "b24123f3970246af99fb220909778a14adf73a8d"},
	{"TestRule404KeepsWhenTheDocTypeIsAbsent#1", "0b03ba9301c2935119175b6897e73ec7a70a2d79"},
	{"TestRule404RemovesWhenTheDocTypeLists#1", "4368b14e6d32169e488d66795432c6259a530328"},
	{"TestRule404SkipsADeletionTheDocTypeCannotConfirm#1", "0b03ba9301c2935119175b6897e73ec7a70a2d79"},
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
