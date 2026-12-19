# Bouncebox: Logic Bounce → iPhone Pipeline

_Plan v2, Dec 18, 2026 (revised after independent review)_

> **Change since v2:** the watch folder is `~/Music/Logic/Bounces` (where Logic
> already bounces), not `~/Bounces`. The plan picked `~/Bounces` to avoid
> privacy prompts, so check that launchd can read this folder.

## Goal
When I bounce a song in Logic Pro, a push notification lands on my iPhone within about a minute. One tap plays it. No AirDrop, no Files app, no Apple Music subscription.

## Requirements
1. Detect new bounces automatically.
2. Never touch a file until Logic has finished writing it.
3. No manual step to get it to the phone.
4. One-tap playback.
5. Re-bouncing a song counts as a new version.
6. Survive sleep, Wi-Fi drops and reboots without losing a bounce.
7. Private (unreleased music) and cheap (cents a month).

## Architecture
```
Logic Pro ──bounce──> ~/Music/Logic/Bounces/
                         │
          [bouncebox: Go daemon, run by launchd]
   1. poll folder every 2s (os.ReadDir; no file handles held)
   2. ready check: no process has it open for WRITING (lsof, ignoring own PID)
      + size/mtime unchanged 5s + afinfo reads a duration
   3. dedup key = path + size + mtime; group WAV/MP3 twins by base name (10s window)
   4. convert → AAC .m4a with afconvert (built into macOS)
   5. upload → private S3 bucket
   6. presigned URL, 24h expiry
   7. ntfy push, Click: <url>
                         ▼
            iPhone ntfy app ──tap──> Safari plays it
```

## Key design decisions (and why)
- **Poll instead of fsnotify.** On macOS, fsnotify (kqueue) opens a file handle on every file in the folder. That makes the daemon show up in `lsof` for every file, and it runs out of handles (launchd's default limit is 256) as the folder grows. Polling one folder every 2s is cheap, holds nothing open, and still feels instant. fsnotify can come back later as an optimization.
- **"Is Logic still writing?" = lsof write mode.** Check `lsof -F pa <file>` and treat the file as busy only if some *other* process has it open with access mode `w` or `u`. Logic can hold a finished file open read-only (for example with "Add to Project Audio Files" checked), so "any process has it open" would wait forever. Size/mtime stability and `afinfo` are backup checks.
- **Verify Logic's behavior before writing logic.** Whether Logic writes in place, writes a temp file and renames it, or rewrites the WAV header at the end is unverified. Night 1 starts by watching real bounces with `sudo fs_usage -w -f filesys Logic`.
- **Dedup on path + size + mtime, not content hash.** A byte-identical re-bounce still counts as a new version (requirement 5).
- **Ignore the past.** On first run, record existing files as already seen. Keep a "seen" set from night 1 so rescans never re-upload.
- **Absolute paths for every tool.** launchd's PATH is only /usr/bin:/bin:/usr/sbin:/sbin. Use `/usr/bin/afconvert`, `/usr/bin/afinfo`, `/usr/sbin/lsof`.
- **Short-lived links.** ntfy.sh topics are readable by anyone who knows the name, and ntfy.sh caches messages. Use a long random topic name and 24h presigned URLs. Accept that the link passes through ntfy.sh.
- **No song names leave the Mac except inside S3.** ntfy.sh only ever sees a generic title ("New bounce 22:41") and a presigned URL. The URL contains the S3 key, so keys are random IDs, not song slugs. Song names live only in the local SQLite state. Self-hosting ntfy was considered and skipped: it needs a public HTTPS host (a ~$5/mo VPS or a tunnel), and iOS pushes still go through ntfy.sh's APNs relay anyway.

## Components
- **Watch folder:** `~/Music/Logic/Bounces` (Logic's default bounce folder; originally planned as `~/Bounces`). Confirm Logic keeps bouncing here across projects. Logic often defaults to each project's own Bounces folder.
- **Filter:** .wav .aif .aiff .mp3 .m4a .caf; skip names starting with `.`. Normalize filenames to Unicode NFC before making slugs.
- **Twin grouping:** if WAV and MP3 of the same name arrive within 10s, send one push (prefer the smaller compressed file as the source).
- **Converter:** `/usr/bin/afconvert -f m4af -d aac@48000 -b 256000 in.wav out.m4a` (forcing 48 kHz avoids AAC rejecting 88.2/96 kHz input). Skip conversion for .m4a/.mp3. Write to a temp dir; delete it on failure.
- **Uploader:** AWS SDK for Go v2. Key `songs/<random-id>.m4a` (opaque, because the key appears in the presigned URL that passes through ntfy.sh; no `x-amz-meta-*` song name either, since anyone holding the URL sees those headers). The bucket name must not identify you or your artists either, Content-Type `audio/mp4`, no Content-Disposition (so it plays in Safari instead of downloading). Bucket: Block Public Access on, default encryption on, lifecycle rule to expire after 90 days.
- **Credentials:** dedicated IAM user with only s3:PutObject and s3:GetObject on this bucket; named profile in `~/.aws/credentials`; `AWS_PROFILE` set in the launchd plist. Never in the repo.
- **Notifier:** POST to `https://ntfy.sh/<random-topic>`. Title = generic `New bounce HH:MM` (ASCII, so no RFC 2047 encoding needed); the body is generic too. Never put a song or artist name in any ntfy header or body. `Click:` header = presigned URL.
- **State store (milestone 5):** SQLite in `~/Library/Application Support/bouncebox/`: key → status (pending, uploaded, notified), song name, S3 key (random ID), timestamps. It is the only place that maps S3 IDs back to song names. It's the retry queue. On wake or restart, retry pending items and regenerate expired URLs.
- **Running:** LaunchAgent plist (RunAtLoad, KeepAlive, EnvironmentVariables); logs to `~/Library/Logs/bouncebox.log`.
- **Config:** `config.yaml`: watch dir, extensions, stability seconds, bucket, region, profile, topic, bitrate.

## Milestones
**Night 1: watch and detect (no AWS yet)**
1. `go mod init bouncebox`; confirm Logic bounces to `~/Music/Logic/Bounces`.
2. Bounce a song while running `sudo fs_usage -w -f filesys Logic | grep Bounces` in Terminal. Write down what you see: temp names, renames, when the file closes.
3. Write the poller: list the folder every 2s and log new or changed files.
4. Add the ready check (lsof write mode ignoring own PID, plus 5s stability) and the seen set. Print `ready: <file>` exactly once.
5. Test: an offline bounce, a real-time bounce, and re-bouncing over an existing file. Push to GitHub.
6. 2-minute phone smoke test: install ntfy on the iPhone, subscribe to a random topic, then run `curl -H "Click: <any public .m4a URL>" -d "test" ntfy.sh/<topic>`. Tap it to confirm Safari plays the file, then lock the phone to see whether playback continues.

**Night 2: convert.** afconvert to .m4a in a temp dir; twin grouping.

**Night 3: S3.** Bucket, IAM user, profile, lifecycle rule; upload and print a presigned URL; open it on the phone.

**Night 4: notify. MVP done.** ntfy push with Click → tap → plays.

**Nights 5–6: harden.** SQLite state and retry queue, backoff, launchd plist, logging, first-run baseline, sleep and Wi-Fi tests, disk-full handling.

**Later: library view.** A private web page or podcast RSS feed listing versions by song (names come from the local SQLite state, since S3 keys are opaque). Needs longer-lived access (CloudFront signed URLs or regenerating the feed), because presigned links expire.

**Optional, later: self-hosted ntfy.** Only if links passing through ntfy.sh become unacceptable. Needs a public HTTPS host and `upstream-base-url: https://ntfy.sh` so iOS still gets instant pushes (ntfy.sh then sees only a message ID, not content).

**Portfolio.** README with the architecture diagram and the design decisions above (they're good interview material), tests, a 1-minute demo video, and a resume line.

## Test checklist
- [x] Unit test: ready detector with a file that grows in chunks, then stops
- [x] Offline bounce, real-time bounce _(runs 2–5; normalize setting not checked)_
- [ ] WAV + MP3 bounced together → one push
- [x] Re-bounce the same name → new version _(run 2)_
- [ ] Filename with spaces and non-ASCII characters _(detection unit-tested; slugging is night 2)_
- [x] "Add to Project Audio Files" checked → still detected _(run 5)_
- [ ] Wi-Fi off mid-upload; Mac asleep mid-upload; reboot with a pending item
- [ ] Bounce while daemon is stopped → picked up on start _(unit-tested; confirm under launchd)_
- [ ] Folder with 300+ files → no errors _(unit-tested with 320)_

## Still unverified
- ~~Exactly how Logic writes bounces~~: answered, see `docs/logic-observations.md`.
- ~~Whether ntfy's Click opens the link on iOS, and whether Safari keeps playing when locked~~: yes to both (Dec 18 smoke test; see below).
- Whether the launchd-run daemon can read `~/Music/Logic/Bounces` without a privacy prompt.

## Phone smoke test result (Dec 18)
ntfy push with `Click:` pointing at a 2:39 bounce converted with the exact
night-2 afconvert command (AAC, 48 kHz, 256 kbps, 5.0 MB from a 42 MB WAV),
served from the Mac over the LAN. Tapping the notification opened Safari and
the song played. It kept playing with the screen locked. The server supported
byte-range requests, which iOS Safari needs for media, so S3 (which also supports
them) should behave the same.

## Cost
About 8 MB per 4-minute song at 256 kbps. S3: cents a month. ntfy.sh: free.
