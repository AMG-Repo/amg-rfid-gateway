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
- T5 re-verify T4 (Risk item 1). Commit: n/a

## Log

- L1 (2026-12-07) user: "dale arrancamos con 156"
- L2 design: closed sessions are written to pending_readings and removed from open_sessions in one transaction (no duplicate/loss window through the async writer); recovery is one transaction (insert with persisted last_seen/read_count, delete rows) run before the aggregator starts.
- L3 verifier T3 FAIL: (1) WAL + synchronous=NORMAL on one pooled connection: a power cut can lose committed journal rows; (2) two sessions with the same first_ns share an upsert key, an older close can delete the newer row; (3) retry-overflow drops sessions from memory but leaves journal rows, recovered on next start with stale snapshot.
- L4 user decision on (1): "synchronous=FULL en todas las conexiones (Recomendado)" — S6: every pooled SQLite connection uses synchronous=FULL (whole cache, not only sessions).
- L5 decision on (3): keep rows; a session dropped from the in-memory retry list is recovered from the journal on the next start at its last journaled read (better than loss); log says so.
