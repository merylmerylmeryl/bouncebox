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
  `ready:` prints about 9s after the file is complete (5s stable, poll slack, convert, upload). The 10s twin window is off by default
  since Dec 21, because the owner doesn't bounce WAV and MP3 together; `-twin 10s` turns it back on.
  Twin grouping is unit-tested only: how Logic writes WAV+MP3 together hasn't been traced yet.
- **Night 4 (S3 + catalog): done.** AWS was set up with `scripts/aws-setup.sh`. First real upload (Dec 19):
  a real bounce uploaded as `songs/<random>.m4a`, with `audio/mp4`, SSE on and no Content-Disposition. The S3
  catalog matched the local one byte for byte, `Cache-Control: no-cache` was set, an unsigned request got 403,
  and the downloaded file played back with the right duration.
- **Night 5 (ntfy): done.** The real push was verified Dec 19 with `-test-notify`: it arrived on the phone, and
  tapping it played the song straight from S3. Each upload sends `fresh bounce!! 🍜` /
  `<title> (<variant>) v<version> is ready, come listen` + artist and link life (reworded Dec 21), and the tap opens a 15-minute presigned S3 link (a tampered signature gets 403).
  With `ntfy.open_player: true` (on in the owner's config since Dec 21), the tap opens `bouncebox://sync` (the iPhone player) instead,
  and the S3 link becomes a "Play in Safari" button. Confirmed with a real tap on the phone Dec 21 (iOS asked for permission first).
- **Night 6 (SQLite state + retry queue): done.** `state.db` replaced `seen.json`. A bounce is queued in the
  same transaction that marks it seen, and each step is saved as it finishes. A failure is retried with backoff
  (30s doubling to a 5 min cap, never dropped), and a restart or a wake from sleep retries right away and starts the backoff over. The S3 key is
  saved before the upload, so a retry overwrites the same object: no orphans. Checked end to end on a scratch
  folder (real lsof/afinfo/afconvert, no S3): a forced catalog-save failure was retried and finished after a restart.
  The wake retry hasn't been seen under a real sleep yet.
- **Night 7 (run and harden): done.** `scripts/launchd.sh install|uninstall|status` builds to a fixed path
  and loads `local.bouncebox` (template `scripts/local.bouncebox.plist`), logging to `~/Library/Logs/bouncebox.log`.
  Verified Dec 19 with scratch-state probe jobs: launchd reads `~/Music/Logic/Bounces` with no prompt and no Full
  Disk Access, and lsof/afinfo/afconvert work under launchd. Installed for real since Dec 19, and it delivered a real
  bounce from the real folder. The Wi-Fi-off, reboot and bounce-while-stopped tests in `docs/running.md` passed Dec 21. The owner dropped the sleep test (not relevant enough).
  A real WAV+MP3 bounce was never traced: the owner doesn't bounce both formats.

- **iPhone player P1 (play one file): works on the phone (Dec 20).** `ios/BounceboxPlayer/` (see its README).
  11 Swift Testing tests pass on the iPhone 16 Pro Max simulator (iOS 27.3), and the README's 5 "verify it yourself"
  checks pass on a Release build. Installed on the owner's iPhone with a free Apple ID; the team and bundle ID
  live in the gitignored `Config/Local.xcconfig`. Disk space is tight on this Mac (about 4 GB free): the iOS
  simulator (about 9 GB) and the phone's DeviceSupport folder (12 GB) are both needed, so don't delete them.
- **iPhone player P2 (the v1 screen): done, confirmed on the phone (Dec 21).** Matches the mockup
  (`ios/design/p2-side-by-side.png`, gitignored). The windows have since lost their black frames on purpose.
  The next song starts by itself while locked.
- **iPhone player P3 (sync + safe downloads): done, confirmed on the phone (Dec 21).** 62 unit and 4 UI tests pass, and so do
  the README's 6 checks on a Release build. The owner connected the phone to the real bucket with the read-only key (Dec 20).
  Offline playback works in airplane mode.
- **iPhone player P4 (delete replaced files): done, confirmed on the phone (Dec 21).** A real new version replaced the old one, and the
  old file was gone from the player and the Files app. 74 unit and 4 UI tests pass, and so do the README's 6 checks on a Release build.
  The hourly check for new songs is unit-tested only. Files replaced before P4 weren't recorded, so they stay on the phone.
- **S3 cleanup (delete replaced songs): done, confirmed on the real bucket (Dec 21).** The Mac user has `s3:DeleteObject` on `songs/*` only, and the new daemon
  is installed. A real new version dropped the two older ones from the catalog, and their files were deleted 15 minutes later;
  every song still listed kept its file. Tracks with leftover old versions are cleaned up at their next bounce.

## iPhone player (`ios/BounceboxPlayer/`)
- XcodeGen: `project.yml` is the source of truth; the `.xcodeproj` and `Generated/Info.plist` are gitignored.
- Only Apple frameworks, no packages, no permissions beyond background audio. All networking stays in `S3Client.swift`: signed
  GETs to the owner's bucket, redirects refused. The owner is wary of security: keep it that way, and keep the README's
  "Verify it yourself" checks passing.
- `SyncModel` runs a sync: `Library.accept(catalog)` plans it, then each song is downloaded, staged in `incoming/`, checked by
  `SongCheck`, and only then installed and listed. Downloads go oldest first, because each arrival goes on top of the list.
- While the app is on screen, `checkWhileOpen` runs `check()` every hour (the owner's choice): a sync that shows nothing and stops at a 304 if the
  catalog's ETag is the last one worked through. It must not retry skipped songs on its own, or a bad file is downloaded at every check.
- `Library` never drops a track, and deletes only files that `install` recorded in `library.json`'s `replaced` list (saved in the
  same write that lists the new version). Never sweep `songs/` for unlisted files: after a damaged index, that would wipe songs the
  Mac no longer has. `deleteReplaced` runs on every `showLibrary` and skips the version in the player.
- The Files app shows Documents, which holds hard links to the newest versions under readable names (`Library.updateShared`). A link
  is recognized by its inode, never by name, so the owner's own files there are never touched. Once a replaced
  file leaves `songs/`, its link can no longer be recognized, so `deleteReplaced` updates the links first and stops if that fails.
- `bouncebox://` (registered in `project.yml`) only runs `check()`. Any app can open it, so never act on what the URL says.
- Nothing is read at `init`: `opened()` loads the library, because iOS can prewarm the app while files are still locked.
- The NEW badge goes when that version starts playing, however it was started (`PlayerModel.onPlay`), or when a new visit starts.
- `PlaylistModel.current` is what's in the player, which can be an older version than the list shows while it plays.
- Tests and the `-sample` launch argument use `FakeS3` (one bucket per test). It, `Sample.swift` and the sample songs are left out
  of Release builds by `EXCLUDED_SOURCE_FILE_NAMES` in `project.yml`.
- `Resources/test.m4a` (the owner's song) and `Config/Local.xcconfig` (Team ID, bundle ID) are gitignored.
- `PlaylistModel` owns the order (`PlayOrder`, pure and tested) and tells `PlayerModel` which song to load.
  `PlayOrder.merge` holds the plan's rule: brand-new tracks go on top, known ones keep their places.
- The background, cat and app icon PNGs are baked from `Art/*.svg` by `Art/render.sh`; edit the SVG, not the PNG.
  The icon is `ramen-cat.svg` scaled up on `app-icon.svg`, so there is only one drawing of the cat.
- Sample songs use the fake names, never the ones in `ios/design/`.
- While a seek is under way, `PlayerModel` ignores AVPlayer's position reports (they're still the old position and made
  the scrubber jump). Read `position`, not `player.currentTime()`. `PlayerSeekTests` guards this.
- All seeks go through `Skip.target`, so nothing can seek below 0 or past the end.

## Layout
- `main.go`: flags, config, first-run baseline, signal handling, wiring, and the poll loop: scan, then
  `Pipeline.Work` on the queue. It calls `RetryNow` at startup and after a poll gap longer than interval + 1 min
  (the Mac slept). Prints `ready: <bounce> -> <S3 key>` to stdout once a bounce is fully delivered; logs go to stderr. Without a local catalog it starts from the S3 one, and is fatal if it
  can't read it, so it never publishes an empty catalog over the phone's library.
- `internal/config/`: loads `config.yaml` (artists, aliases, optional S3 and ntfy). Unknown keys are errors. The format
  is in `config.example.yaml` (fake names).
- `internal/pipeline/`: `Work` takes each due job through its steps, saving after each: `pending` (parse,
  convert, choose and save the S3 key, upload `songs/<32 hex>`) → `uploaded` (add to catalog, save locally) →
  `cataloged` (publish and notify, each tracked separately so a retry redoes only what failed) → `done`. Every
  step is safe to repeat, because a crash can land between its effect and its save. Names are re-parsed at each
  step rather than stored. A file that changed or vanished before upload becomes `gone` (a re-bounce is its own
  job). Unparseable names go to the catalog's `unsorted` list. `Message()` builds the notification text.
- **Deleting from S3** (`deleteReplaced` in the pipeline) runs after the jobs, with its own backoff, so it never holds up a bounce.
  `Catalog.Superseded` picks the old versions, `addToCatalog` queues their keys (the `deletions` table) before saving the catalog, and
  they're deleted once `LinkExpiry` has passed. Never delete a key that the local catalog or the one just read from S3 still lists.
- `internal/notify/`: ntfy client. It uses the JSON API (posted to the server root), so non-ASCII titles work and
  the topic never appears in a URL or error message.
- `internal/catalog/`: catalog.json model (format in `docs/PLAN.md`). The local file is the source of truth.
  `TrackID` is pinned by a test; never change it (the phone keys on it).
- `internal/store/`: `Store` interface; `S3` (SDK v2) and `Mem` (tests). Tests run the real SDK against an httptest fake.
- `internal/watch/watcher.go`: poll loop. `Scan()` does one poll and returns the keys that became ready.
  Twin grouping lives here too: a ready file is held for `TwinWindow` (and while a same-name twin is still being written),
  then `Seen.Release(best, twins)` queues one file per name (m4a > mp3 > uncompressed) and marks the rest skipped.
  Held files aren't in `Seen` yet, so a restart rediscovers them instead of dropping them. `Seen` is an interface
  (state.DB in production, `memSeen` in the tests).
- `internal/convert/`: `Converter.Convert` runs afconvert into a temp dir under `-work`, checks the output's duration
  against the source's, and cleans up on failure. .m4a/.mp3 bounces pass through unchanged. `Result.Cleanup()` never touches the original.
- `internal/watch/ready.go`: `OpenForWriting` (lsof) and `Duration` (afinfo).
- `internal/state/`: SQLite (`modernc.org/sqlite`, pure Go, no cgo), one row per bounce key. Statuses:
  `baseline`, `twin`, `gone` and `done` are final; `pending`, `uploaded` and `cataloged` are queued. `Has` is served
  from an in-memory copy of the keys. WAL mode, so `sqlite3` can read it while the daemon runs:
  `sqlite3 ~/Library/Application\ Support/bouncebox/state.db "select path, status, attempts, last_error from bounces where status not in ('baseline', 'done')"`.
- `parser/`: pure filename parser (no I/O). `New(Config)` validates the artists, variants and
  aliases. `Parse(name)` returns the fields, or `OK=false` with a `Reason` (the name isn't uploaded).
  Its tests use real bounce names with the artist and track names faked.

## Commands
```sh
go test ./...                 # unit tests + real lsof/afinfo/afconvert tests (skip if the tools are missing)
go vet ./... && gofmt -l .
# try it without touching real state (a config with no s3: section doesn't upload)
go run . -dir /tmp/b -state /tmp/b-state.db -work /tmp/b-work -catalog /tmp/b-catalog.json -config /tmp/b-config.yaml
go run .                      # watches ~/Music/Logic/Bounces
go run . -test-notify         # push the newest catalog version to the phone, then exit
scripts/launchd.sh install    # (re)build and run as a LaunchAgent; also status, uninstall (docs/running.md)
```
Defaults: `-dir ~/Music/Logic/Bounces`, `-interval 2s`, `-stable 5s`, `-twin 0`, `-work ~/Library/Caches/bouncebox`,
and in `~/Library/Application Support/bouncebox/`: `-config config.yaml` (required), `-state state.db`, `-catalog catalog.json`.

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
  says `ready at HH:MM` instead, and a test checks that nothing names the song in that mode.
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
originally said `~/Bounces` to avoid macOS privacy prompts. That turned out to be unnecessary: a launchd job reads
`~/Music/...` without a prompt (verified Dec 19). If a macOS update changes that, startup logs a Full Disk Access hint.
Real filenames (names faked here) look like `____NOVA KITE - STATIC HEART v1.4 12-08-26.wav` and
`111 nova kite - PAPER MOON - v2.0 12-10-26.wav`. They have spaces,
punctuation like `;(`, and prefixes like `____` and `111`, so slugging (night 2) must handle them.
