---
status: "accepted; amended by 0022"
date: 2026-12-03
decision-makers: repository owner
---

# Replay history onto git fast-import

Source: rebuild proposal, decision 9.

## Context and Problem Statement

Each replayed Version is written by four or five git processes through the real index and working tree, and an interrupted pull needs a touched-path rollback.

## Decision Outcome

Chosen option: a writer interface with a `git fast-import` implementation, built within the rebuild in phase 5. A dual-writer helper runs both writers on every scenario and the old writer is deleted only after both produce identical tip commit IDs, index and working tree, including on real v15 and v16.

### Consequences

* Good, because an interrupt leaves the export unchanged and replay gets faster.
* Bad, because phase 5 adds about two weeks and a temporary second writer.
* Good, because an interrupt or a failure during the replay leaves the export's branch, index and working tree untouched, pinned by `TestReplayInterruptAfterEachCommit`.
* Good, because replaying 2,000 commits onto a 200-file export takes 0.56 s instead of 20.5 s, 36 times faster (`BenchmarkReplayWriters`, 3 iterations each, 20 CPUs, 13th Gen Intel Core i9-13900H, git 2.56.1, go 1.27.4):

  | writer | ns/op | commits/s |
  | --- | --- | --- |
  | per-commit | 20,514,032,328 | 97 |
  | fast-import | 561,718,950 | 3,561 |

* Neutral, because of recorded deviations from the per-commit writer:
  * an abort finishes the stream with `done` and deletes the scratch ref, so fast-import writes no crash report;
  * replayed commits are not signed and run no hooks;
  * paths containing a newline are refused;
  * when an untracked file stands where a replay writes a directory and later removes it, the replay succeeds and leaves the file alone, where the per-commit writer stopped with an error at the write below the file;
  * binary comparisons pin the replay tip and the reconcile commit field by field, because `site.toml` holds wall-clock fields.
