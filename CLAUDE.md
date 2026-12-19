# Bouncebox

Go daemon for macOS: when Logic Pro bounces a song, push a notification to the
iPhone (via ntfy) that plays the file with one tap. Full plan and rationale:
`docs/PLAN.md`. Read it before changing design-level behavior.

## Status
- **Night 1 (watch + detect): done.** Verified against real offline, re-bounce,
  and real-time bounces, with "Add to Project Audio Files" on
  (`docs/logic-observations.md`). Phone smoke test passed (ntfy Click opens Safari, and playback continues when locked).
  WAV+MP3 together waits for twin grouping (night 3). Non-ASCII names are unit-tested only (low priority).
- **Night 2 (parser + aliases): done.** Checked against every real bounce name. Not yet
  wired into `main.go`. The artist list and aliases will come from `config.yaml`.
- Next: night 3 (afconvert to .m4a, WAV/MP3 twin grouping), night 4 (S3 + catalog),
  night 5 (ntfy), nights 6–7 (SQLite state, launchd, hardening).

## Layout
- `main.go`: flags, first-run baseline, signal handling. Prints `ready: <path>` to stdout; logs go to stderr.
- `internal/watch/watcher.go`: poll loop. `Scan()` does one poll and returns the keys that became ready.
- `internal/watch/ready.go`: `OpenForWriting` (lsof) and `Duration` (afinfo).
- `internal/watch/seen.go`: persisted seen set (JSON for now; SQLite replaces it in milestone 6).
- `parser/`: pure filename parser (no I/O). `New(Config)` validates the artists, variants and
  aliases. `Parse(name)` returns the fields, or `OK=false` with a `Reason` (the name isn't uploaded).
  Its tests use real bounce names with the artist and track names faked.

## Commands
```sh
go test ./...                 # unit tests + real lsof/afinfo tests (skip if the tools are missing)
go vet ./... && gofmt -l .
go run . -dir /tmp/b -state /tmp/b-seen.json   # try it without touching real state
go run .                      # watches ~/Music/Logic/Bounces
```
Defaults: `-dir ~/Music/Logic/Bounces`, `-interval 2s`, `-stable 5s`,
`-state ~/Library/Application Support/bouncebox/seen.json`. `config.yaml` comes
later; flags are enough for now.

## Rules (from the plan; don't regress these)
- **Poll with `os.ReadDir`, not fsnotify.** kqueue holds a handle on every file
  (shows up in lsof, runs out of handles past launchd's limit of 256). Never hold a file open between polls.
- **Ready = stable for `-stable`, AND no *other* process has it open with lsof
  mode `w`/`u`, AND afinfo reads a duration > 0.** Read-only opens don't count:
  Logic may keep finished bounces open read-only. Ignore our own PID.
- **Dedup key = path + size + mtime**, never a content hash. A byte-identical re-bounce is a new version.
- **First run baselines the folder** (existing files are marked seen). The watch folder already has
  dozens of old bounces; they must never be uploaded.
- **Absolute tool paths** (`/usr/sbin/lsof`, `/usr/bin/afinfo`,
  `/usr/bin/afconvert`). launchd's PATH is only `/usr/bin:/bin:/usr/sbin:/sbin`.
- A transient error (folder missing, lsof failure, disk full) is logged and
  retried. It must not crash the daemon or drop a bounce.
- **Secrets never go in the repo**: AWS creds live in a named profile in `~/.aws/credentials`, and the
  ntfy topic name is effectively a password.
- **No song or artist names reach ntfy.sh.** Notification titles and bodies are
  generic (`New bounce HH:MM`), and S3 keys are random IDs, because the key is in
  the presigned URL. Song names live only in local state.
- **The repo is public: no personal details.** Before committing logs, traces or
  examples from real bounces, replace real artist and track names with fake ones
  (e.g. "nova kite - PAPER MOON"), and replace the home path with `/Users/me`.
- Tests use the fake clock and fake busy/duration hooks in `watcher_test.go`;
  don't add `time.Sleep`-based tests for watcher logic.

## How Logic writes a bounce (verified, see docs/logic-observations.md)
- Writes straight to the final name with no temp file or rename. One read-write
  descriptor is held for the whole bounce.
- After that close, about 90ms of brief read-write reopens patch bytes in place.
  The size stays the same and only the mtime changes. This is why stability tracks mtime, not just size.
- A re-bounce unlinks the old file, then creates a new one at the same path.

## Watch folder notes
Real bounces land in `~/Music/Logic/Bounces` (Logic's default). The plan
originally said `~/Bounces` to avoid macOS privacy prompts. Check that the
launchd-run daemon can read `~/Music/...` without a prompt once the plist exists.
Real filenames (names faked here) look like `____NOVA KITE - STATIC HEART v1.4 12-08-26.wav` and
`111 nova kite - PAPER MOON - v2.0 12-10-26.wav`. They have spaces,
punctuation like `;(`, and prefixes like `____` and `111`, so slugging (night 2) must handle them.
