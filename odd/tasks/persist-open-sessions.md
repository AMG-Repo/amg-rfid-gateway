# Persist open reading sessions across restarts (#156, G8)

Branch `feat/persist-open-sessions` from origin/main 8ebb966 (v0.8.8). Worktree
`/home/jesus/Work/amg-rfid-gateway-worktrees/persist-open-sessions`.

## Specs

- S1 Issue #156 proposal (verbatim): "Persist a session when it opens (and update it on close) in the local SQLite, and recover open sessions on startup, closing them by their last read time."
- S2 Issue #156 acceptance (verbatim): "Test: a session open at shutdown is recovered and closed after restart."
- S3 User scope decision: "Solo agregador (Recomendado)" — persist/recover reading sessions only; auto-confirm passes keep their current warm-up; restoring passes is a separate issue.
- S4 User frequency decision: "Al abrir + checkpoint cada 5 s (Recomendado)" — insert on open, batch upsert every 5 s of changed sessions, delete on close; at most ~5 s of a session's reads lost.
- S5 User clean-shutdown decision: "Dejarlo igual (Recomendado)" — clean shutdown keeps emitting open sessions; persistence only covers power loss, SIGKILL, OOM and crashes.

## Tasks

- T1 [S1-S5] cache: `open_sessions` table + OpenSessions/CloseSessions/RecoverOpenSessions; aggregator journal (insert on open, 5 s checkpoint, atomic close); main recovers on start before antennas. Route: inline, test-first. Commit: 6a40df0 (done; ~620 lines, one slice: cache + aggregator + wiring are one behavior)
- T2 [S1] README: document persistence and its limits (docs last, per user). Commit: next commit (done)
- T3 independent verify (Risk item 1: new table + readings written on recovery). Commit: n/a. Verdict FAIL (3 defects, see L3) -> T4
- T4 [S1,S4,S5,S6] fix verify defects: synchronous=FULL on every pooled connection (DSN); journal keyed by a per-session id (no shared row for equal first-read times); retry-overflow keeps journal rows so the next start recovers them (logged). Route: inline, test-first. Commit: see git log (fix commit after 88f90c6)
- T5 re-verify T4 (Risk item 1). Commit: n/a. Verdict FAIL (5 edge findings, see L6) -> T6
- T6 [S1,S4,S6] fix T5 findings (L6 a-e). Route: worker, test-first. Commit: 1789666 (done)
- T7 re-verify T6 (Risk item 1). Commit: n/a. Verdict FAIL (L7) -> T8
- T8 [S5,S6] fix T7 findings (L7 a-b). Route: worker, test-first. Commit: 1b62b5e (done)
- T9 re-verify T8 (Risk item 1). Commit: n/a. Verdict PASS S1-S6 (L8)

## Log

- L1 (2026-12-07) user: "dale arrancamos con 156"
- L2 design: closed sessions are written to pending_readings and removed from open_sessions in one transaction (no duplicate/loss window through the async writer); recovery is one transaction (insert with persisted last_seen/read_count, delete rows) run before the aggregator starts.
- L3 verifier T3 FAIL: (1) WAL + synchronous=NORMAL on one pooled connection: a power cut can lose committed journal rows; (2) two sessions with the same first_ns share an upsert key, an older close can delete the newer row; (3) retry-overflow drops sessions from memory but leaves journal rows, recovered on next start with stale snapshot.
- L4 user decision on (1): "synchronous=FULL en todas las conexiones (Recomendado)" — S6: every pooled SQLite connection uses synchronous=FULL (whole cache, not only sessions).
- L5 decision on (3): keep rows; a session dropped from the in-memory retry list is recovered from the journal on the next start at its last journaled read (better than loss); log says so.
- L6 verifier T5 FAIL findings to fix (parent decision, in scope of S1/S4/S6):
  a) S6: a configured `file:` data_path URI bypasses the DSN pragmas (internal/cache/sqlite.go sqliteDSN). Fix: `file:` URIs also get busy_timeout and synchronous(FULL) appended (`?` or `&` as needed); exact `:memory:` stays unchanged. Test: a `file:` URI path yields synchronous=2 on several pooled connections.
  b) S1: if startup recovery fails, rows remain and a new run's wall-clock-seeded ids could collide with them. Fix: WithJournal raises the aggregator's lastID above the journal's largest existing session_id when the journal can report it (e.g. cache.SQLite.MaxOpenSessionID). Test: with a leftover row of id N >= seed, a new session gets id > N and the leftover row is untouched.
  c) L5 wording: a session evicted from the retry list is only recoverable if its journal row exists (its open insert or a checkpoint succeeded). Fix: overflow log says journaled sessions are recovered on the next start; no promise otherwise.
  d) S4: a failed Checkpoint still advances Run's checkpoint timer, so one failure can leave ~10 s unpersisted. Fix: only advance the timer after a successful Checkpoint (retry on the next 1 s tick). Test via an observable effect (e.g. a fake journal whose first OpenSessions checkpoint call fails is retried on the next tick).
  e) README.md:14: "up to the last 5s" is not an upper bound when SD writes fail. Fix wording: normally up to the last 5 s; more if writing to the cache fails.
- L7 verifier T7 FAIL findings (parent decision):
  a) S6: modernc.org/sqlite v1.48.2 sorts `_pragma` values (busy_timeout first, then lexicographic), so a URI's own `_pragma=synchronous(NORMAL)` can win over the appended FULL on new pooled connections. Fix: enforce synchronous=FULL on every new connection regardless of DSN, e.g. with the driver's connection hook (`sqlite.RegisterConnectionHook` or equivalent in v1.48.2; confirm in the module source that it runs after DSN pragmas), and keep the DSN pragma. Test: a `file:` URI that sets `_pragma=synchronous(NORMAL)` still yields synchronous=2 on several pooled connections.
  b) S5: a clean stop calls FlushAll once; a transient CloseSessions failure (e.g. a lock beyond busy_timeout) leaves the session only at its older journal snapshot, while the old path got the async writer's retries. Fix: ShutdownQueue retries the final FlushAll a bounded number of times (3 attempts with a short backoff, like the writer) while it fails. Test: a fake journal whose first CloseSessions fails and second succeeds -> ShutdownQueue returns nil and the session is closed exactly once.
  c) Out of scope (pre-existing, not #156): a `file:` data_path with a query gets `/cache.db` appended after the query by cmd/gateway path joining. Not fixed here; candidate follow-up issue.
- L8 verifier T9: S1-S5 and L7 b PASS; S6 tests PASS; the driver source check was interrupted and completed by the parent: modernc.org/sqlite@v1.48.2 newConn applies DSN _pragma values (conn.go:77) before Open runs connection hooks (driver.go:113-117); a failing hook closes the connection and returns "connection hook: ..." (connection rejected, acceptable under S6). Non-blocking: the hook applies to every modernc connection in the process (only internal/cache uses it). Follow-up issue candidate: L7 c (file: data_path with a query + cache.db joining).
