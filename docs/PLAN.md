# Bouncebox: Logic Bounce → My Own iPhone Music Player

_Plan v4, Dec 19, 2026. v3 plus the lean player v1 design (one screen, colors, controls, safe automatic downloads). Mockup: https://claude.ai/artifact/JTnpXc6bXvgJ2rTB7tBT8h_

## Goal
When I bounce a song in Logic Pro, the file ends up **stored on my iPhone inside my own music player** within about a minute, playable offline. The player reads the filename to work out artist, song, variant and version, files the bounce under the right track, and **replaces the old version with the new one in every playlist**. Old versions are deleted from both the phone and S3; the original WAVs stay in the Mac's Bounces folder. A push notification tells me it arrived. No AirDrop, no Files app, no Apple Music subscription.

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
- **Song names in notifications are opt-out.** Revised Dec 19: the notification shows the song title, version and artist. They pass through ntfy.sh, which caches messages for about 12 hours and shows them to anyone who has the topic name. With a random topic, that's an acceptable risk for unreleased titles. `ntfy.hide_names: true` says "ready at 22:41" instead of the song. S3 keys stay random IDs with no song names in metadata, because the key is in every presigned URL.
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
    {"source": "vox - TAKE #12.aif", "reason": "no known artist, no version", "added": "2026-12-18T22:41:00Z"}
  ]
}
```
- Track IDs are stable: `trk_` + the first 12 hex characters of sha256(artist, title, variant), lower-cased, so they survive re-parses. A test pins the value.
- Versions are newest first: highest version, then date, then `added` (upload time). `date` is null when the name has none.
- Re-bouncing the same version number replaces that entry.
- **Only the newest version is kept (decided Dec 19).** Once a newer version is uploaded and the new catalog is published, the daemon deletes the older version's object from S3 and drops it from the catalog. Deletion happens only after both succeed, so a failed upload never leaves a track with no file. Needs `s3:DeleteObject` on `songs/*` for the Mac's write user (update the policy in `docs/aws-setup.md`). Recovery: re-bounce or re-upload from the WAV in `~/Music/Logic/Bounces`; if that WAV is deleted too, the old version is gone for good.
- `unsorted` lists names that didn't parse. They aren't uploaded; they're listed so the phone can show what was skipped.
- The daemon's local `catalog.json` is the source of truth, and it's published after each change. A single S3 PUT replaces an object atomically, so the phone sees the old or the new catalog, never half of one. That makes the planned temp-key-then-copy step unnecessary. The catalog is served with `Cache-Control: no-cache`.
- If the local catalog is missing, the daemon starts from the one in S3, so it never publishes an empty catalog over the phone's library.

## How the app reads S3
- **MVP:** a second IAM user with read-only access (s3:GetObject on this bucket). Its keys are entered once in the app's settings and stored in the iOS Keychain. The app signs its requests. Fine for a personal app.
- **Later (portfolio upgrade):** a tiny Go Lambda behind an HTTPS endpoint that checks a secret token and returns presigned URLs. No AWS keys on the phone.

## Player app (SwiftUI): v1 is lean
**Scope of v1: one screen.** A single playlist, "Latest bounces": every track, each at its newest version, with the player docked at the bottom. No other screens yet. Mockup: https://claude.ai/artifact/JTnpXc6bXvgJ2rTB7tBT8h

**Must work in v1**
- Play (from the top) and Shuffle buttons; play/pause, previous, next, a scrubber you can drag, and **−5 / +5 second** skip buttons (5, not 10).
- "Synced · N new" status under the title: plain text, not a button. N = versions that arrived since the app was last opened and haven't been played yet (Dec 21; coming back within 10 minutes counts as the same visit; a first sync of an empty phone shows none).
- **Reorder by dragging** (long-press and drag on iPhone, like most music apps). The custom order is saved locally. A brand-new track goes to the top; a new version of an existing track keeps that track's spot.
- Each row shows title + badges over artist · date on the left, and duration (white) over version on the right.
- **The core feature:** when a new version of a track arrives, it replaces the old one in the playlist, in the same position, marked NEW until it's played. Track identity = artist + title + variant, so a "no vox" version never replaces the full mix. The old version's file is deleted from the phone once the new one is verified.
- Offline playback; keeps playing when locked; lock-screen and Control Center controls.
- Fast: opens straight to the playlist from the local index, then syncs in the background. Nothing waits on the network.
- Target device: iPhone 16 Pro Max (440 × 956 pt). Lay out for it first; other sizes just need to not break.

**Look (final v1 mockup, Dec 19)**
Mockup: https://claude.ai/artifact/JTnpXc6bXvgJ2rTB7tBT8h. Tidal-style layout on a nightcore night-city background, iPhone 16 Pro Max.

*Screen, top to bottom*
- "BOUNCEBOX" wordmark, top left.
- Header: cover tile (neon pink ramen cat, 3/4 view, happy slanted eyes, white chopsticks), "PLAYLIST" label, **Latest bounces** title, pink "✓ Synced · 1 new" line under it.
- Play (lilac pill) and Shuffle (dark pill, purple-blue 2px border).
- Track list on a dark tint: number · title (fuchsia when playing) · tag chips (outlined: NO VOX, NO GUITAR) · NEW badge (pink) · artist · date underneath; right side: duration (white) over version (lavender). No download checkmarks. Drag to reorder.
- Player card docked at the bottom (near-black, 2px blue-violet border): solid fuchsia music-note tile, title (fuchsia), artist · date · version, scrubber (fuchsia fill), then −5 (counterclockwise arrow), previous, play/pause (lilac circle), next, +5 (clockwise arrow).

*Background (decorative, behind everything)*
- Five wide black buildings plus a lighter back row. Big rounded-rectangle windows, one color per building: fuchsia or blue-violet. No frames, dividers or sills (removed Dec 20; the mockup still has them); light top-to-bottom gradient; small corner shine; soft glow in the window's color. About 4 windows per building are dark.
- White and lavender four-point twinkle stars with a purple glow, scattered unevenly.
- Nearly white crescent moon, upper right, with a soft pink glow.
- Dark tint behind the list and player down to the bottom edge; lights behind the header dimmed about 50% so text stays readable.
- On iOS: bundle the city, stars and moon as one vector or @3x image; don't draw hundreds of shapes at runtime.

*Colors*
- Page `#0E0B24` · panels `#1A1442` · player card `#010104` with `#471DFF` border · list tint `#0E0B24` at ~90%
- Text `#F1ECFF` · muted `#B7A9FF` · outlines `#7A5CFF` (Shuffle border `#5630FF`)
- Fuchsia (playing title, scrubber, note, Synced) `#FF4FD8` · NEW badge `#F6B6DD` · Play / play-pause fill `#E4DDFF`
- Windows: fuchsia `#FF6FE0 → #F22EC2 → #C8129A`, violet `#A283FF → #7A45FF → #5A24EE`; moon `#FFF4FC`

*Type (decided Dec 19):* the app uses the built-in iOS fonts: SF Pro Rounded, heavy, for the BOUNCEBOX wordmark and the "Latest bounces" title; SF Pro for everything else. (The mockup uses Inter and M PLUS Rounded 1c, which look nearly the same; bundling those is an option later.)

*Art:* **No AI art.** The ramen cat is a simple vector placeholder icon. Later, a real artist draws the mascot, who could bob her head to the beat.

**Design handoff to Claude Code**
Files in `ios/design/` (gitignored: the mockup shows real artist names and song titles, and the repo is public):
- `mockup.png`: exported from the mockup (Share › Export › PNG, 2×). What the screen should look like.
- `bouncebox-mockup-source.html`: the mockup's full source (sent in chat Dec 19). Exact sizes, spacing, all text, and the SVG shapes for the cat, music note, icons, city, stars and moon. It doesn't open as a normal web page, but Claude Code can read it. Use this instead of the HTML export.
- Fonts aren't included in exports (the mockup loads them from Google Fonts). The app uses SF Pro / SF Pro Rounded instead; see *Type* above.

Prompt for the screen step (P2):
```
Build the main screen in SwiftUI to match ios/design/mockup.png.
Use the "Look" section of docs/PLAN.md for colors and fonts, and
ios/design/bouncebox-mockup-source.html for exact sizes, spacing,
text and SVG shapes (cat, music note, icons).
Target iPhone 16 Pro Max (440x956 pt).
Turn the city background (buildings, stars, moon) into one asset
in Assets.xcassets instead of drawing it in code.
When done, run it in the simulator and show me a screenshot next
to the mockup.
```
Then compare side by side, name what's off ("moon too small", "rows too tall"), and have it fix those until it matches.

**Automatic downloads, done safely**
Downloads start on their own, with these guards:
- **Trusted source only.** Files come only from my private bucket. Only the Mac's write user can add files; the phone's key is read-only, so a leaked phone key can't plant anything.
- **Only expected files.** Download only keys that the catalog lists and that look exactly like `songs/<32 hex>.m4a` (Content-Type `audio/mp4`) or `.mp3` (`audio/mpeg`, because the Mac uploads MP3 bounces as they are). Anything else is skipped and logged.
- **Verify before use.** Download to a temp file, check the byte count matches the catalog, check AVFoundation opens it and the duration matches (±1s), then move it into the library. A failed or half download never shows up as a track; it retries later.
- **Never delete because of the catalog.** If a track disappears from the catalog, mark it "not on Mac" instead of deleting it. If a new catalog would drop more than half the tracks at once, ignore it and show a warning (protects against a broken or empty catalog wiping the phone).
- **Wi-Fi only by default**, with a setting to allow cellular.
- **Storage:** only the newest version of each track is kept. The old file is removed from the phone only after the new one passes verification, so a track is never left with nothing to play. Show total storage used in settings.
- Audio files are only ever played, never opened as anything else, so a bad file can't do more than fail to play.

**Later (not v1)**
- Multiple playlists, smart playlists (This week, Unfinished, By artist, Instrumentals), a library screen, mascot animation. (Version history and A/B compare are off the table while old versions are deleted.)

**Under the hood**
- **Playback:** AVPlayer; audio session `.playback` plus the "Audio" background mode; MPNowPlayingInfoCenter and MPRemoteCommandCenter for lock-screen controls (skip-backward and skip-forward commands with 5-second intervals).
- **Storage:** files in Application Support, with readable hard links in Documents so they show in the Files app (Dec 20, on request). Local index in one small JSON file, `library.json`, written atomically (P3; simpler than SwiftData or SQLite for a few dozen tracks).
- **Sync:** on launch, on returning to the app, on pull-to-refresh, every hour while the app is on screen (Dec 21; a conditional GET, so an unchanged catalog isn't sent again), and when opened from the notification. iOS background refresh is unreliable, so don't count on it.
- **Notification tap:** `Click: bouncebox://sync` opens the app, which syncs (Dec 21; `ntfy.open_player`, off by default because the player is optional). The player ignores what the link says, since any app can open it. The play link stays as a "Play in Safari" button, for when the song can't be downloaded yet (cellular).
- **Distribution (decided Dec 19):** free Apple ID for now; reinstall from Xcode every 7 days. Upgrade to the Apple Developer Program ($99/yr) only if that gets annoying or real push notifications are wanted.

## Components (Mac side)
- **Watch folder:** `~/Music/Logic/Bounces` (Logic's default). Confirm that Logic keeps bouncing here across projects.
- **Filter:** .wav .aif .aiff .mp3 .m4a .caf; skip names starting with `.`. Normalize to Unicode NFC.
- **Twin grouping:** if a WAV and an MP3 of the same name arrive within the `-twin` window, upload one (prefer the compressed file). Off by default since Dec 21: I don't bounce both, and it added 10s to every bounce.
- **Converter:** `/usr/bin/afconvert -f m4af -d aac@48000 -b 256000 in.wav out.m4a`; skip for .m4a/.mp3; temp dir, deleted on failure. (Verified Dec 18: 42 MB WAV → 5.0 MB m4a, plays on the phone.)
- **Uploader:** AWS SDK for Go v2; key `songs/<random-id>.m4a`; Content-Type `audio/mp4`; no Content-Disposition. Bucket: Block Public Access on, encryption on. **No auto-expire lifecycle rule on songs**, since the player library depends on them (the catalog can be pruned deliberately later).
- **Credentials:** write user (PutObject/GetObject on `songs/*` and `catalog.json`, plus ListBucket) for the Mac in `~/.aws/credentials`, named by `s3.profile` in `config.yaml`; separate read-only user for the phone. Never in the repo. Policies: `docs/aws-setup.md`.
- **Notifier:** ntfy JSON publish (topic in the body, not the URL); title `fresh bounce!! 🍜`, body `<title> (<variant>) v<version> is ready, come listen` then `<artist> · link works for 15 min` (or `ready at HH:MM, come listen` with `hide_names`); `click` = 15-min presigned URL. With `open_player: true` it's `bouncebox://sync`, and the presigned URL is a button.
- **State store:** SQLite `state.db` in `~/Library/Application Support/bouncebox/`, one row per bounce key: status (`pending` → `uploaded` → `cataloged` → `done`; also `baseline`, `twin`, `gone`), S3 key (saved before the upload), version ID, duration, bytes, published/notified flags, attempts, next try, last error, timestamps. Parsed fields aren't stored: the parser is pure, so each step re-parses the name. Retries back off from 30s to 5 min with no give-up (the cap was 1h until Dec 21; after a real outage on Dec 19 a song could wait up to an hour once the network was back); restart and wake retry right away and start the backoff over (Wi-Fi is often still reconnecting at that first retry).
- **Running:** LaunchAgent `local.bouncebox` (RunAtLoad, KeepAlive, 30s throttle, `ProcessType` Standard, launchd's PATH spelled out), installed by `scripts/launchd.sh`; log at `~/Library/Logs/bouncebox.log`. See `docs/running.md`.
- **Config:** `config.yaml` (gitignored): watch dir, extensions, stability seconds, artists list, variant tags, bucket, region, profile, topic, bitrate.

## Milestones
**✅ Night 1: watch and detect.** Poller, ready check, persistent seen set, first-run baseline; 26 tests; real-bounce runs 2–5; phone smoke test passed.

**Mac pipeline**
- **✅ Night 2: parser.** Pure Go package (`parser/`) with table-driven tests built from all 37 real filenames (names faked), plus artist and title aliases. Checked against the real bounce folder.
- **✅ Night 3: convert.** afconvert to .m4a (output duration checked, temp dir cleaned up on failure); twin grouping in the watcher. Real WAV: 42 MB → 5.0 MB in about 1s. The WAV+MP3 bounce itself is still untraced.
- **✅ Night 4: S3 + catalog.** Bucket, two IAM users, upload with a random key, catalog.json written atomically. Setup: `scripts/aws-setup.sh` (see `docs/aws-setup.md`). First real upload verified Dec 19.
- **✅ Night 5: notify.** ntfy push with the song name (opt-out) and a 15-min presigned play link; `-test-notify` to check it. The real push was verified Dec 19: tapping it played the song from S3. _Dec 21: with `open_player: true`, a tap opens the player and the S3 link is a "Play in Safari" button._
- **✅ Night 6: state + retry queue.** `state.db` (SQLite) replaces `seen.json`. Bounces are queued when they're marked seen, every step is saved, and failures retry with backoff (30s → 5 min cap, never dropped). A restart or wake retries at once. The S3 key is saved before the upload, so retries can't orphan objects.
- **✅ Night 7: run and harden.** launchd plist, log file, sleep and Wi-Fi tests (including the wake retry), check that launchd can read the Music folder. _Plist, install script and log done; launchd reads `~/Music` with no prompt (Dec 19). Wi-Fi-off, reboot and bounce-while-stopped tests passed Dec 21; the sleep test was dropped. Details: `docs/running.md`._

**✅ Mac follow-up:** old-version cleanup in S3 (delete after the new version is uploaded and cataloged; policy gets DeleteObject). _(Dec 21: live, and confirmed on the real bucket. Old files are kept until their notification link expires. A late bounce of an older version number deletes nothing, and tracks with leftover old versions are cleaned up at their next bounce.)_

**iPhone player** (free Apple ID; reinstall every 7 days)
- **✅ P1: play one file.** _(Dec 20: runs on the phone; plays when locked; lock-screen ±5 works.)_ Xcode project; play a bundled m4a; play/pause, scrubber, −5/+5; background audio; lock-screen controls. Proves the hardest iOS parts first.
- **✅ P2: the v1 screen.** _(Dec 20: matches the mockup in the simulator. Dec 21: on the phone, the next song starts by itself while locked.)_ Build the mockup's playlist + docked player in SwiftUI with the colors above, from a hard-coded sample catalog, including drag to reorder.
- **✅ P3: sync + safe downloads.** _(Dec 20: works in the simulator against a fake S3; the phone is connected to the real bucket. Dec 21: offline playback works on the phone.)_ Settings for the read-only keys (Keychain); fetch catalog.json; automatic downloads with every guard above; local index.
- **✅ P4: version replacement.** _(Dec 21: confirmed on the phone with a real bounce.)_ New version replaces old in place, NEW badge, old file deleted from the phone after the new one is verified; tests for the no-vox rule and the "catalog dropped half the tracks" guard. **v1 done.**
- **Later:** multiple playlists, smart playlists, library screen, mascot art.

**Later:** Go Lambda token endpoint to replace phone AWS keys; real push via APNs to replace ntfy; AI fallback for odd filenames.

**Portfolio:** README with the architecture diagram and these design decisions, tests, a 1-minute demo video (bounce in Logic → phone notification → plays in my player), and a resume line.

## Test checklist
- [x] Unit test: ready detector with a file that grows in chunks, then stops
- [x] Offline bounce, real-time bounce _(runs 2–5; normalize setting not checked)_
- [x] Re-bounce the same name → new version _(run 2)_
- [x] "Add to Project Audio Files" checked → still detected _(run 5)_
- [ ] Parser: all 13 real filenames produce the expected artist / title / variant / version / date
- [x] WAV + MP3 bounced together → one upload _(unit-tested only; I don't bounce both formats)_
- [ ] Filename with spaces and non-ASCII characters (detection unit-tested; parsing night 2)
- [x] New version replaces old in the playlist on the phone, same position, marked NEW, and the old file is deleted _(P4, Dec 21: replacing and deleting confirmed on the phone; position and NEW unit-tested)_
- [x] −5 / +5 buttons skip exactly 5 seconds, also from the lock screen _(P1, Dec 20: unit-tested; works on the phone's lock screen)_
- [x] "Synced · N new" count matches what arrived since the last open _(P3, Dec 20: unit-tested)_
- [x] Drag to reorder; order survives an app restart and a sync _(Dec 20: UI-tested in the simulator; Dec 21: confirmed on the phone)_
- [x] Half-finished or wrong-size download never appears as a track _(P3, Dec 20: unit-tested)_
- [x] Catalog that drops most tracks is ignored, with a warning; nothing deleted _(P3, Dec 20: unit-tested)_
- [ ] Cellular off by default: no downloads until on Wi-Fi
- [x] Old version deleted from S3 only after the new upload and catalog both succeed; failed upload leaves the old one in place _(Dec 21: deletion confirmed on the real bucket; the failure cases are unit-tested)_
- [x] No-vox version does not replace the full mix _(P4, Dec 21: unit-tested)_
- [x] Phone offline (airplane mode) → downloaded songs still play _(Dec 21, on the phone)_
- [x] Locked phone keeps playing in the player app; lock-screen controls work _(P1, Dec 20)_
- [x] Wi-Fi off during a bounce; reboot with a pending item _(Dec 21; the sleep test was dropped)_
- [x] Bounce while daemon is stopped → picked up on start _(Dec 21: confirmed under launchd)_
- [ ] Folder with 300+ files → no errors (unit-tested with 320)

## Still unverified
- Answered: ntfy on iOS opens `bouncebox://` from `Click:`, after iOS asks for permission (Dec 21, on the phone); how Logic writes bounces (`docs/logic-observations.md`); ntfy Click opens Safari and playback continues when locked (Dec 18 smoke test); a launchd job reads `~/Music/Logic/Bounces` with no privacy prompt (Dec 19).

## Decisions (Dec 19)
- Free Apple ID for now; reinstall every 7 days until it's annoying.
- Keep only the newest version of each track, on the phone and in S3.

## Cost
About 5–8 MB per song. S3 storage: cents a month at this volume. ntfy.sh: free. Apple Developer Program: not for now ($99/yr if ever).
