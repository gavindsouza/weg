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
	{"TestCloneReplayScenario#1", "bf5e262326379c9ccc16036347fc33bb000c2066"},
	{"TestPullAsksTheSiteForEachRow/narrowed_list#1", "44dfcf50d7fb45155cf7c9762204662057e50356"},
	{"TestPullAsksTheSiteForEachRow/short_page#1", "b092a586f42ec90c085c29dbf652695a4a0a731c"},
	{"TestPullConfirmsModuleMoves#1", "ad9ea73eb0a6938eb33890173ad488a461e2c844"},
	{"TestPullCreditsOnlyDeletionsInWindow#1", "25a31b83d3c953088a25afd4fe42e1e30383268f"},
	{"TestPullDecodesVersionValues/code#1", "7a9b9d19b0d2b6d05f7006f8343264d43a7542fe"},
	{"TestPullDecodesVersionValues/html_and_json#1", "d83ccb4f7b798803734540a26a617c8ada661c5d"},
	{"TestPullDecodesVersionValues/int#1", "de399ecd279df9734938e925d598c571d792b828"},
	{"TestPullDecodesVersionValues/select#1", "66481d965a964fede5eb6e5a85c64987d1a30a92"},
	{"TestPullDecodesVersionValues/text#1", "917a3697ab4e0a89253645f9955ce51c1f2c74be"},
	{"TestPullDecodesVersionValues/unreadable_meta#1", "480a3a96ed7af6d965bfc47bf41d235b8a20f807"},
	{"TestPullDeletedAndRecreatedInWindow#1", "efec37097d73b8ff154602ecfd692b63418838eb"},
	{"TestPullDeletionStaysInsideExport#1", "33c597c0d0eb679b13d469cef63cfb508b0bc6a0"},
	{"TestPullKeepsEverythingWithUnknownPushBaseline#1", "c1af8ffd8676f48046862115068995925955d245"},
	{"TestPullKeepsRecordRestoredInWindow/incomplete_fetch#1", "1b576a5824ac42b061e450e8375c28ed9105a784"},
	{"TestPullKeepsRecordRestoredInWindow/short_list#1", "1b576a5824ac42b061e450e8375c28ed9105a784"},
	{"TestPullKeepsRecordRestoredInWindow/short_list_with_baseline#1", "1b576a5824ac42b061e450e8375c28ed9105a784"},
	{"TestPullKeepsUnpushedLocalFiles#1", "f887c538a1ade8c124c44bc2a89d2f7312dad166"},
	{"TestPullKeepsUnreadableDocumentWithVersion#1", "84b97e43d0ffbc599f2d74016a9a4983e6577774"},
	{"TestPullKeepsWhatTheSiteStillHas#1", "5ee4d9cef2b108066b2ce625c3c632f7b8b70acd"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=#1", "bc0c8b46d4ff1c99655da900010cd518da1c26f7"},
	{"TestPullRemovesWhatTheSiteNoLongerExports/history/dir=catalog#1", "7aa8fa6dae409068cd71d53c262e1f404369d081"},
	{"TestPullReplaysDeletions/dir=#1", "932e43855c23fd9fcd0fe8122e799770c7ebe78c"},
	{"TestPullReplaysDeletions/dir=catalog#1", "92a6e6260ab2b70550d68641c8877b6106f26e7c"},
	{"TestPullVersionKinds/child_rows#1", "89eb705216d61ae182b34b78c19b9dac7dc5d9f9"},
	{"TestPullVersionKinds/context_keys#1", "36ccfef5f69780e2446c823296fdd0ad3b4c0cb6"},
	{"TestPullVersionKinds/created_and_edited#1", "e186602755a1aad852b8534a5c79b3923b371682"},
	{"TestPullVersionKinds/created_in_window#1", "e2b21c4c864fe2abca1011b7b07035c4eff958f5"},
	{"TestPullVersionKinds/identical_versions#1", "c7ca871629d847ea3bf926d430b9d8d052c411eb"},
	{"TestPullVersionKinds/insert_version#1", "a9715cc1f284b257c616cdd3d4ef0dd1c42d08fc"},
	{"TestPullVersionKinds/insert_version_clone#1", "bcb1784841c89e9a3b3ae294b6c0e6f0e0460fca"},
	{"TestPullVersionKinds/rename#1", "0569e19786954e100f9cd04f5c1ee4be732e8313"},
	{"TestPullVersionKinds/update#1", "d2a99f8ba8893476c0ff0a6fd8c44d8d94a75fea"},
	{"TestPullWarnsWhenADeletionTakesLocalWork#1", "d4e426af93859413f2705410af7bb88aa188abc0"},
	{"TestPullWithoutBaselineKeepsReintroducedDocument#1", "0868f69faccf4899780a7d1c6fef9106a195d814"},
	{"TestPullWithoutPushBaseline#1", "8c5f5d6c5a723631595ab53d69e55232a384f440"},
	{"TestPullWithoutTrashAccess#1", "33ad80a3e4a41221690e00800ce39f7b7308653d"},
	{"TestReconstructHistoryPull#1", "bf864805f23c5701b18f35af38e3e505cfe4ac08"},
	{"TestReconstructHistoryPull#2", "0c4ca6a20feae9a7bee8f9e11ea374fae41c49e3"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#1", "728c99ec63f5428797512614352ec17ed3f6b0a9"},
	{"TestReconstructHistoryPullFailedPullLeavesExportUnchanged#2", "eea224669c2d19ec7562b2f07964709f4ff7ce21"},
	{"TestReconstructHistoryPullFetchFailure#1", "98fb59b0e222ebaf0923a544d68aefcf12df9d32"},
	{"TestReconstructHistoryPullGitFailure#1", "728c99ec63f5428797512614352ec17ed3f6b0a9"},
	{"TestReconstructHistoryPullInSubdirectory#1", "bb6791328c9e2b974148e4f11e2d40d48a0c7b93"},
	{"TestReconstructHistoryPullKeepsStagedWorkOutOfReplay#1", "2706aeb9f6e96dda0672cc5067c6f731ddb0b2c1"},
	{"TestReconstructHistoryPullRefusesEscapingPath#1", "977ba43a9414b29ef97317841c2f2cac6a60bee7"},
	{"TestReconstructHistoryPullUnknownTimeZone#1", "728c99ec63f5428797512614352ec17ed3f6b0a9"},
	{"TestReplayInterruptAfterEachCommit/n=1#1", "bf864805f23c5701b18f35af38e3e505cfe4ac08"},
	{"TestReplayInterruptAfterEachCommit/n=2#1", "bf864805f23c5701b18f35af38e3e505cfe4ac08"},
	{"TestReplayInterruptAfterEachCommit/n=3#1", "bf864805f23c5701b18f35af38e3e505cfe4ac08"},
	{"TestReplayInterruptAfterEachCommit/n=4#1", "bf864805f23c5701b18f35af38e3e505cfe4ac08"},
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
	{"TestRule404KeepsWhenTheDocTypeDoesNotList#1", "447846fa45406a20317f3fe54441d844f4b99d60"},
	{"TestRule404KeepsWhenTheDocTypeIsAbsent#1", "c1af8ffd8676f48046862115068995925955d245"},
	{"TestRule404RemovesWhenTheDocTypeLists#1", "ac0ca8bb7ae3306da56d69e3216f259bc2a8063d"},
	{"TestRule404SkipsADeletionTheDocTypeCannotConfirm#1", "c1af8ffd8676f48046862115068995925955d245"},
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
