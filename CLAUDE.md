# Bouncebox

Go daemon for macOS: when Logic Pro bounces a song, push a notification to the
iPhone (via ntfy) that plays the file with one tap. Full plan and rationale:
`docs/PLAN.md`. Read it before changing design-level behavior.

## Status
- **Night 1 (watch + detect): done.** Verified against real offline, re-bounce,
  and real-time bounces, with "Add to Project Audio Files" on
  (`docs/logic-observations.md`). Phone smoke test passed (ntfy Click opens Safari, and playback continues when locked).
  Non-ASCII names are unit-tested only (low priority).
- **Night 2 (parser + aliases): done.** Checked against every real bounce name.
- **Night 3 (convert + twins): done.** A real 42 MB WAV converts to a 5.0 MB m4a in about 1s, and
  `ready:` prints about 19s after the file lands (5s stable, 10s twin window, poll slack).
  Twin grouping is unit-tested only: how Logic writes WAV+MP3 together hasn't been traced yet.
- **Night 4 (S3 + catalog): done.** AWS was set up with `scripts/aws-setup.sh`. First real upload (Dec 19):
  a real bounce uploaded as `songs/<random>.m4a`, with `audio/mp4`, SSE on and no Content-Disposition. The S3
  catalog matched the local one byte for byte, `Cache-Control: no-cache` was set, an unsigned request got 403,
  and the downloaded file played back with the right duration. The daemon hasn't run on the real bounce folder yet.
- **Night 5 (ntfy): code done; the real push is untested until the topic is in config.yaml.** Each upload sends
  `<title> (<variant>) · v<version>` / `<artist> · Tap to play…`, and the tap opens a 15-minute presigned
  S3 link. A real presigned link from the bucket was checked: no-credentials GET returned 206 audio/mp4, and a
  tampered signature got 403. To check the push: add `ntfy.topic`, then `go run . -test-notify`.
  `bouncebox://sync` is unused until the app exists.
- Known gap (night 6): any failure after a bounce is ready (convert, upload, publish) is logged and the
  bounce isn't retried, because it's already marked seen. A failed catalog publish does catch up on the next
  change or restart. A crash between the song upload and the catalog save leaves an orphan object.
- Next: real `-test-notify` check, then nights 6–7 (SQLite state + retry queue, launchd, hardening).

## Layout
- `main.go`: flags, config, first-run baseline, signal handling, wiring. Prints `ready: <bounce> -> <S3 key>` to
  stdout per upload; logs go to stderr. Without a local catalog it starts from the S3 one, and is fatal if it
  can't read it, so it never publishes an empty catalog over the phone's library.
- `internal/config/`: loads `config.yaml` (artists, aliases, optional S3 and ntfy). Unknown keys are errors. The format
  is in `config.example.yaml` (fake names).
- `internal/pipeline/`: one bounce: parse → convert → upload `songs/<32 hex>` → add to catalog → save locally
  → publish → notify. The song goes up before the catalog that points at it. Notification failures don't undo
  the upload. Unparseable names go to the catalog's `unsorted` list. `Message()` builds the notification text.
- `internal/notify/`: ntfy client. It uses the JSON API (posted to the server root), so non-ASCII titles work and
  the topic never appears in a URL or error message.
- `internal/catalog/`: catalog.json model (format in `docs/PLAN.md`). The local file is the source of truth.
  `TrackID` is pinned by a test; never change it (the phone keys on it).
- `internal/store/`: `Store` interface; `S3` (SDK v2) and `Mem` (tests). Tests run the real SDK against an httptest fake.
- `internal/watch/watcher.go`: poll loop. `Scan()` does one poll and returns the keys that became ready.
  Twin grouping lives here too: a ready file is held for `TwinWindow` (and while a same-name twin is still being written),
  then one file per name is reported (m4a > mp3 > uncompressed) and all of them are marked seen. Held files
  aren't in the seen set yet, so a restart rediscovers them instead of dropping them.
- `internal/convert/`: `Converter.Convert` runs afconvert into a temp dir under `-work`, checks the output's duration
  against the source's, and cleans up on failure. .m4a/.mp3 bounces pass through unchanged. `Result.Cleanup()` never touches the original.
- `internal/watch/ready.go`: `OpenForWriting` (lsof) and `Duration` (afinfo).
- `internal/watch/seen.go`: persisted seen set (JSON for now; SQLite replaces it in milestone 6).
- `parser/`: pure filename parser (no I/O). `New(Config)` validates the artists, variants and
  aliases. `Parse(name)` returns the fields, or `OK=false` with a `Reason` (the name isn't uploaded).
  Its tests use real bounce names with the artist and track names faked.

## Commands
```sh
go test ./...                 # unit tests + real lsof/afinfo/afconvert tests (skip if the tools are missing)
go vet ./... && gofmt -l .
# try it without touching real state (a config with no s3: section doesn't upload)
go run . -dir /tmp/b -state /tmp/b-seen.json -work /tmp/b-work -catalog /tmp/b-catalog.json -config /tmp/b-config.yaml
go run .                      # watches ~/Music/Logic/Bounces
go run . -test-notify         # push the newest catalog version to the phone, then exit
```
Defaults: `-dir ~/Music/Logic/Bounces`, `-interval 2s`, `-stable 5s`, `-twin 10s`, `-work ~/Library/Caches/bouncebox`,
and in `~/Library/Application Support/bouncebox/`: `-config config.yaml` (required), `-state seen.json`, `-catalog catalog.json`.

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
- **Song names reach ntfy.sh only by choice.** The owner chose to show them (Dec 19). `ntfy.hide_names: true`
  switches to a generic `New bounce HH:MM`, and a test checks that nothing names the song in that mode.
  S3 keys are always random IDs, because the key is in the presigned URL.
- **Play links are short-lived:** `ntfy.link_expiry`, default 15m (S3 allows at most 7 days).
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
