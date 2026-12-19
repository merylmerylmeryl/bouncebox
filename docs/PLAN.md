# Bouncebox: Logic Bounce → My Own iPhone Music Player

_Plan v3, Dec 18, 2026. Merges the repo plan (night 1 results, privacy decisions) with the player and filename-parser design._

## Goal
When I bounce a song in Logic Pro, the file ends up **stored on my iPhone inside my own music player** within about a minute, playable offline. The player reads the filename to work out artist, song, variant and version, files the bounce under the right track, and **replaces the old version with the new one in every playlist** (older versions stay in that track's history). A push notification tells me it arrived. No AirDrop, no Files app, no Apple Music subscription.

## Requirements
1. Detect new bounces automatically.
2. Never touch a file until Logic has finished writing it.
3. No manual step to get it to the phone.
4. Files stored on the phone for offline playback, with background and lock-screen playback.
5. Smart library: parse filenames, group versions under one track, newest version wins in playlists.
6. Re-bouncing a song counts as a new version.
7. Survive sleep, Wi-Fi drops and reboots without losing a bounce.
8. Private (unreleased music) and cheap.

## Architecture
```
Logic Pro ──bounce──> ~/Music/Logic/Bounces/
                         │
          [bouncebox: Go daemon on the Mac, run by launchd]
   1. poll folder every 2s                                  ✅ night 1
   2. ready check (lsof write mode, 5s stable, afinfo)      ✅ night 1
   3. seen set (path + size + mtime)                        ✅ night 1
   4. parse filename → artist / title / variant / version / date
   5. convert → AAC .m4a (afconvert)
   6. upload audio → private S3, key songs/<random-id>.m4a
   7. update catalog.json in S3 (all tracks + versions + song names)
   8. ntfy push: song title (or generic, if hide_names), tap plays a 15-min presigned link
      (Click opens the app once it exists)
                         │
                         ▼
          [Bouncebox Player: SwiftUI app on the iPhone]
   - fetch catalog.json, diff against local library
   - download new versions into the app's own storage
   - newest version replaces old in every playlist
   - plays offline; background + lock-screen controls
```

**Why it works on iOS:** every iPhone app is sandboxed and can't see the Mac or other apps' files. The player doesn't need special access. The Mac daemon publishes a catalog, and the app knows where to look for it and downloads what's new.

## Key design decisions (and why)
- **Poll instead of fsnotify.** fsnotify (kqueue) holds a handle on every file, shows up in `lsof`, and hits launchd's 256-handle limit as the folder grows. Polling every 2s holds nothing open and still feels instant.
- **"Is Logic still writing?" = lsof write mode**, ignoring our own PID. Logic can hold a finished file open read-only ("Add to Project" checked). Size/mtime stability and `afinfo` are backups. Confirmed by real bounces (run 5); see `docs/logic-observations.md`.
- **Dedup on path + size + mtime, not content hash**, so a byte-identical re-bounce still counts as a new version.
- **Ignore the past.** First run marks existing files as seen.
- **Absolute paths for every tool** (launchd's PATH is minimal).
- **Parsing happens on the Mac, in Go.** Easy to test against real filenames, keeps any AI API key off the phone, and it's the resume-worthy part.
- **Playlists hold tracks, not files.** A playlist entry points at a track (artist + title + variant). At play time it resolves to that track's newest version, so a new bounce updates every playlist automatically.
- **Song names in notifications are opt-out.** Revised Dec 19: the notification shows the song title, version and artist. They pass through ntfy.sh, which caches messages for about 12 hours and shows them to anyone who has the topic name. With a random topic, that's an acceptable risk for unreleased titles. `ntfy.hide_names: true` goes back to a generic "New bounce 22:41". S3 keys stay random IDs with no song names in metadata, because the key is in every presigned URL.
- **Short-lived links.** Long random ntfy topic; presigned URLs expire in 15 minutes by default (`ntfy.link_expiry`). Tapping an old notification won't play; the app will cover that case.

## Filename parser (v1 rules, from real bounce names)
Examples (names faked): `111 nova kite - PAPER MOON - v3.1 12-17-26.wav`, `____GLASSWING - no vox - MOTH QUEEN v1.2 12-07-26.wav`, `111 nova kite - purr x3 (no vox) v1.0 12-07-26.wav`.
1. Strip the extension.
2. Strip sorting junk at the start: any run of digits and underscores, with or without spaces (`111 `, `_`, `____`, `1_`, `111nova`). Safe because no artist name starts with a digit or an underscore.
3. Pull the date off the end: `MM-DD-YY` (optional; an impossible date makes the name unparseable).
4. Pull the version: `v<major>.<minor>`, as its own segment or stuck to the end of the title. Minor is compared as an integer (v2.10 > v2.9). Must be `v` + digit, so `x3` stays in the title.
5. Pull variant tags anywhere, as a segment or in parentheses: `no vox`, `no guitar` (extendable list).
6. Split the rest on ` - `. The first segment is the artist, matched case-insensitively against a known list (from `config.yaml`) and shown in a canonical spelling.
7. Whatever is left is the title, kept as typed, emoticons included (`u never call ;(`, `purr x3`).
- **Required:** known artist, version, title. Missing any → unparseable (not uploaded).
- **Track identity** = artist + title (case-insensitive) + variant. "PAPER MOON (no vox)" is its own track, so an instrumental never replaces the full mix.
- **Newest version** = highest version number; ties broken by date, then file time.
- **Version and date are kept and shown**, e.g. "PAPER MOON · v3.1 · 12-17-26". Only the sorting junk is dropped from the display. Original files are never renamed.
- **Unparseable names** go to an "Unsorted" list with the raw filename, never silently guessed. Optional later: an AI fallback that suggests fields, cached, which I can correct.
- **Corrections:** an aliases file (e.g. a typo'd title → the canonical title) that the parser checks first.

## catalog.json (the contract between Mac and phone)
```json
{
  "updated": "2026-12-18T22:41:00Z",
  "tracks": [{
    "id": "trk_8bfbee6934a2",
    "artist": "Nova Kite",
    "title": "PAPER MOON",
    "variant": null,
    "versions": [
      {"id": "ver_c21d0e9a4b17", "version": "3.1", "date": "2026-12-17",
       "key": "songs/9b7e2d…(32 hex).m4a", "duration": 159.2, "bytes": 5012345,
       "source": "111 nova kite - PAPER MOON - v3.1 12-17-26.wav",
       "added": "2026-12-18T22:41:00Z"}
    ]
  }],
  "unsorted": [
    {"source": "vox - MAIN #31.aif", "reason": "no known artist, no version", "added": "2026-12-18T22:41:00Z"}
  ]
}
```
- Track IDs are stable: `trk_` + the first 12 hex characters of sha256(artist, title, variant), lower-cased, so they survive re-parses. A test pins the value.
- Versions are newest first: highest version, then date, then `added` (upload time). `date` is null when the name has none.
- Re-bouncing the same version number replaces that entry. The old object stays in the bucket.
- `unsorted` lists names that didn't parse. They aren't uploaded; they're listed so the phone can show what was skipped.
- The daemon's local `catalog.json` is the source of truth, and it's published after each change. A single S3 PUT replaces an object atomically, so the phone sees the old or the new catalog, never half of one. That makes the planned temp-key-then-copy step unnecessary. The catalog is served with `Cache-Control: no-cache`.
- If the local catalog is missing, the daemon starts from the one in S3, so it never publishes an empty catalog over the phone's library.

## How the app reads S3
- **MVP:** a second IAM user with read-only access (s3:GetObject on this bucket). Its keys are entered once in the app's settings and stored in the iOS Keychain. The app signs its requests. Fine for a personal app.
- **Later (portfolio upgrade):** a tiny Go Lambda behind an HTTPS endpoint that checks a secret token and returns presigned URLs. No AWS keys on the phone.

## Player app (SwiftUI)
- **Playback:** AVPlayer; audio session category `.playback` plus the "Audio" background mode, so it keeps playing when locked; lock-screen and Control Center controls via MPNowPlayingInfoCenter and MPRemoteCommandCenter.
- **Storage:** files in the app's Application Support folder (not visible in Files). Local library index in SwiftData or SQLite.
- **Sync:** on launch, on pull-to-refresh, and when opened from the notification. Fetch the catalog, download missing versions, then update the library. iOS background refresh is unreliable, so don't count on it.
- **Version policy (default; confirm):** keep the newest version of every track downloaded. Older versions are listed in the track's history and downloaded on demand, then evicted later.
- **Screens:** Library (tracks grouped by artist, newest version shown), Track (version history, play any version), Playlists, Now Playing.
- **Smart playlists:** Latest of everything; This week's bounces; Unfinished (no version marked final); By artist; Instrumentals (variant = no vox). A/B compare between the last two versions at the same timestamp comes later.
- **Notification tap:** the ntfy `Click:` header uses a custom URL scheme (`bouncebox://sync`) to open the app and sync. **Unverified:** whether ntfy on iOS opens custom schemes. Fallback: the tap opens Safari (proven to work), and the app syncs next time it opens.
- **Distribution:** the Apple Developer Program ($99/yr) is practically required. With a free Apple ID the app must be reinstalled from Xcode every 7 days. Push notifications to my own app (replacing ntfy later) also need it.

## Components (Mac side)
- **Watch folder:** `~/Music/Logic/Bounces` (Logic's default). Confirm that Logic keeps bouncing here across projects.
- **Filter:** .wav .aif .aiff .mp3 .m4a .caf; skip names starting with `.`. Normalize to Unicode NFC.
- **Twin grouping:** if a WAV and an MP3 of the same name arrive within 10s, upload one (prefer the compressed file).
- **Converter:** `/usr/bin/afconvert -f m4af -d aac@48000 -b 256000 in.wav out.m4a`; skip for .m4a/.mp3; temp dir, deleted on failure. (Verified Dec 18: 42 MB WAV → 5.0 MB m4a, plays on the phone.)
- **Uploader:** AWS SDK for Go v2; key `songs/<random-id>.m4a`; Content-Type `audio/mp4`; no Content-Disposition. Bucket: Block Public Access on, encryption on. **No auto-expire lifecycle rule on songs**, since the player library depends on them (the catalog can be pruned deliberately later).
- **Credentials:** write user (PutObject/GetObject on `songs/*` and `catalog.json`, plus ListBucket) for the Mac in `~/.aws/credentials`, named by `s3.profile` in `config.yaml`; separate read-only user for the phone. Never in the repo. Policies: `docs/aws-setup.md`.
- **Notifier:** ntfy JSON publish (topic in the body, not the URL); title `<title> (<variant>) · v<version>`, body `<artist> · Tap to play…` (or `New bounce HH:MM` with `hide_names`); `click` = 15-min presigned URL. It becomes `bouncebox://sync` once the app exists.
- **State store:** SQLite `state.db` in `~/Library/Application Support/bouncebox/`, one row per bounce key: status (`pending` → `uploaded` → `cataloged` → `done`; also `baseline`, `twin`, `gone`), S3 key (saved before the upload), version ID, duration, bytes, published/notified flags, attempts, next try, last error, timestamps. Parsed fields aren't stored: the parser is pure, so each step re-parses the name. Retries back off from 30s to 1h with no give-up; restart and wake retry right away and start the backoff over (Wi-Fi is often still reconnecting at that first retry).
- **Running:** LaunchAgent `local.bouncebox` (RunAtLoad, KeepAlive, 30s throttle, `ProcessType` Standard, launchd's PATH spelled out), installed by `scripts/launchd.sh`; log at `~/Library/Logs/bouncebox.log`. See `docs/running.md`.
- **Config:** `config.yaml` (gitignored): watch dir, extensions, stability seconds, artists list, variant tags, bucket, region, profile, topic, bitrate.

## Milestones
**✅ Night 1: watch and detect.** Poller, ready check, persistent seen set, first-run baseline; 26 tests; real-bounce runs 2–5; phone smoke test passed.

**Mac pipeline**
- **✅ Night 2: parser.** Pure Go package (`parser/`) with table-driven tests built from all 37 real filenames (names faked), plus artist and title aliases. Checked against the real bounce folder.
- **✅ Night 3: convert.** afconvert to .m4a (output duration checked, temp dir cleaned up on failure); twin grouping in the watcher. Real WAV: 42 MB → 5.0 MB in about 1s. The WAV+MP3 bounce itself is still untraced.
- **✅ Night 4: S3 + catalog.** Bucket, two IAM users, upload with a random key, catalog.json written atomically. Setup: `scripts/aws-setup.sh` (see `docs/aws-setup.md`). First real upload verified Dec 19.
- **✅ Night 5: notify.** ntfy push with the song name (opt-out) and a 15-min presigned play link; `-test-notify` to check it. The real push was verified Dec 19: tapping it played the song from S3. Later: test whether `Click: bouncebox://sync` opens the app (once it exists).
- **✅ Night 6: state + retry queue.** `state.db` (SQLite) replaces `seen.json`. Bounces are queued when they're marked seen, every step is saved, and failures retry with backoff (30s → 1h cap, never dropped). A restart or wake retries at once. The S3 key is saved before the upload, so retries can't orphan objects.
- **Night 7: run and harden.** launchd plist, log file, sleep and Wi-Fi tests (including the wake retry), check that launchd can read the Music folder. _Plist, install script and log done; launchd reads `~/Music` with no prompt (Dec 19). Manual tests: `docs/running.md`._

**iPhone player** (decide on the $99 developer account before starting)
- **P1: play one file.** Xcode project; play a bundled m4a; background audio; lock-screen controls. Proves the hardest iOS parts first.
- **P2: sync.** Settings screen for the read-only keys (Keychain); fetch catalog.json; download newest versions; show a plain list.
- **P3: library.** Tracks grouped by artist, newest version shown, version history screen, Unsorted list.
- **P4: playlists.** Manual playlists of tracks that auto-resolve to the newest version, plus the smart playlists.
- **P5: polish.** URL scheme from the notification, download-on-demand for old versions, storage cleanup, A/B compare.

**Later:** Go Lambda token endpoint to replace phone AWS keys; real push via APNs to replace ntfy; AI fallback for odd filenames.

**Portfolio:** README with the architecture diagram and these design decisions, tests, a 1-minute demo video (bounce in Logic → phone notification → plays in my player), and a resume line.

## Test checklist
- [x] Unit test: ready detector with a file that grows in chunks, then stops
- [x] Offline bounce, real-time bounce _(runs 2–5; normalize setting not checked)_
- [x] Re-bounce the same name → new version _(run 2)_
- [x] "Add to Project Audio Files" checked → still detected _(run 5)_
- [ ] Parser: all 13 real filenames produce the expected artist / title / variant / version / date
- [ ] WAV + MP3 bounced together → one upload
- [ ] Filename with spaces and non-ASCII characters (detection unit-tested; parsing night 2)
- [ ] New version replaces old in a playlist on the phone; old version still in history
- [ ] No-vox version does not replace the full mix
- [ ] Phone offline (airplane mode) → downloaded songs still play
- [ ] Locked phone keeps playing in the player app; lock-screen controls work
- [ ] Wi-Fi off mid-upload; Mac asleep mid-upload; reboot with a pending item
- [ ] Bounce while daemon is stopped → picked up on start (unit-tested; confirm under launchd)
- [ ] Folder with 300+ files → no errors (unit-tested with 320)

## Still unverified
- Whether ntfy on iOS opens a custom URL scheme (`bouncebox://`) from `Click:`.
- Answered: how Logic writes bounces (`docs/logic-observations.md`); ntfy Click opens Safari and playback continues when locked (Dec 18 smoke test); a launchd job reads `~/Music/Logic/Bounces` with no privacy prompt (Dec 19).

## Open decisions
- Apple Developer Program ($99/yr) before starting the player?
- Version policy: keep only the newest version downloaded (default), or keep every version on the phone?

## Cost
About 5–8 MB per song. S3 storage: cents a month at this volume. ntfy.sh: free. Apple Developer Program: $99/yr if chosen.
