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
- T3 independent verify (Risk item 1: new table + readings written on recovery). Commit: n/a

## Log

- L1 (2026-12-07) user: "dale arrancamos con 156"
- L2 design: closed sessions are written to pending_readings and removed from open_sessions in one transaction (no duplicate/loss window through the async writer); recovery is one transaction (insert with persisted last_seen/read_count, delete rows) run before the aggregator starts.
