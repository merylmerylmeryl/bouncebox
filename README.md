# bouncebox

**Bounce a song in Logic Pro, and about 10 seconds later your iPhone buzzes. One tap plays it.**

No AirDrop, no Files app, no cables, no Apple Music subscription. bouncebox is a small Go daemon that runs in
the background on your Mac. It notices when Logic finishes writing a bounce and converts it to AAC. It uploads
it to your own private S3 bucket and sends a push notification whose tap plays the song straight from S3, even
with the phone locked. A native iPhone player downloads each new version too, so your latest bounces play offline.

```
Logic Pro ──bounce──▶ ~/Music/Logic/Bounces/
                           │   polled every 2s
                           ▼
   ┌──────────────────── bouncebox (Go, launchd) ────────────────────┐
   │ 1. ready?   stable 5s + nobody has it open for writing (lsof)   │
   │             + a valid audio duration (afinfo)                   │
   │ 2. parse    "nova kite - PAPER MOON v1.2 12-19-26.wav"          │
   │             → artist / title / variant / version / date         │
   │ 3. convert  WAV → 256 kbps AAC .m4a (afconvert)                 │
   │ 4. upload   private S3, random key songs/<32 hex>.m4a           │
   │ 5. catalog  catalog.json: every track and version               │
   │ 6. notify   ntfy push; the tap opens a 15-minute presigned link │
   └───────── every step saved in SQLite and retried until done ─────┘
                           │
                           ▼
     iPhone: notification → tap → plays
             Bouncebox Player → syncs the catalog → plays offline
```

**Status:** v1 works end to end on real bounces: the Mac daemon runs in the background under launchd, and the
[iPhone player](#the-iphone-player) keeps the newest version of every song on the phone. For what might come later,
see [Roadmap](#roadmap).

---

## Quick start

### What you need
- A Mac with macOS and [Go 1.27+](https://go.dev/dl/) (`brew install go`).
- An AWS account (storage costs cents a month) and the AWS CLI 2.32+ (`brew install awscli`).
- An iPhone with the free [ntfy app](https://docs.ntfy.sh/subscribe/phone/).
- Logic Pro. Any app works, though, as long as it writes audio files into a folder (`-dir`).

### 1. Get the code and check it works
```sh
git clone <this repo's URL> && cd bouncebox
go test ./...
```

### 2. Create the S3 bucket and keys (one command)
```sh
aws login     # browser sign-in; gives the CLI short-lived admin credentials
scripts/aws-setup.sh bouncebox-songs-$(openssl rand -hex 4) us-east-1
```
This creates a private, encrypted bucket and two least-privilege IAM users. The Mac's user can only write songs
and the catalog, and delete songs a newer version replaced. The phone's user is read-only. The Mac keys go into the `[bouncebox]`
profile in `~/.aws/credentials`, and the script prints the `s3:` block for your config. Re-running it is safe.
Details and the exact policies: [docs/aws-setup.md](docs/aws-setup.md).

### 3. Pick a notification topic
```sh
echo bouncebox-$(openssl rand -hex 8)
```
In the ntfy app on your iPhone, tap **+** and subscribe to that topic on `ntfy.sh`. Treat the topic like a
password: anyone who knows it can read your notifications.

### 4. Write your config
```sh
mkdir -p ~/Library/Application\ Support/bouncebox
cp config.example.yaml ~/Library/Application\ Support/bouncebox/config.yaml
open -e ~/Library/Application\ Support/bouncebox/config.yaml
```
List your artist names. Paste in the `s3:` block from step 2 and the ntfy topic from step 3:
```yaml
artists:
  - Nova Kite
s3:
  bucket: bouncebox-songs-xxxxxxxx
  region: us-east-1
  profile: bouncebox
ntfy:
  topic: bouncebox-xxxxxxxxxxxxxxxx
```

### 5. Try it in the foreground
```sh
go run .
```
You should see `s3: bucket … is reachable`, then `first run: recorded N existing files as already seen`. Files
already in the folder are never uploaded. Now bounce something from Logic, named as described in
[Naming your bounces](#naming-your-bounces). About 10 seconds after Logic finishes, the log prints `ready:` and
your phone buzzes. Tap the notification to play the song.

`go run . -test-notify` re-sends the notification for the newest upload, which is handy for checking the phone side.

### 6. Run it in the background for good
```sh
scripts/launchd.sh install     # builds, installs a LaunchAgent, starts it (and at every login)
scripts/launchd.sh status      # running? pid, last exit code, end of the log
tail -f ~/Library/Logs/bouncebox.log
```
Stop with `Ctrl-C` first if step 5 is still running. Run `install` again after pulling new code. To stop for
good, run `scripts/launchd.sh uninstall`: it keeps your config, state and catalog. No Full Disk Access is needed
to read `~/Music`.

### 7. Install the iPhone player (optional)
You need Xcode with the iOS platform and `brew install xcodegen`. A free Apple ID is enough, but then the app has to be
reinstalled from Xcode every 7 days.
```sh
cd ios/BounceboxPlayer
cp Config/Local.xcconfig.example Config/Local.xcconfig   # then add your Team ID and a bundle ID
xcodegen generate
open BounceboxPlayer.xcodeproj                           # pick your iPhone and press Run
```
In the app, tap **Connect** and enter the bucket, the region and the **phone's** read-only key from step 2. More in
[the player's README](ios/BounceboxPlayer/README.md).

To make notifications open the player instead of Safari, add `open_player: true` under `ntfy:` in your config and run
`scripts/launchd.sh install` again.

---

## Naming your bounces

bouncebox files each bounce under a track by reading its filename, so the phone knows that `v1.3` replaces `v1.2`.

```
nova kite - PAPER MOON v1.2 12-19-26.wav
└─artist─┘  └─title──┘ └ver┘ └─date─┘
```

| Part | Rule |
|---|---|
| Artist | First ` - `-separated segment. Must be in `artists:` in your config. Matching ignores case, and the canonical spelling is shown. |
| Title | The rest, kept exactly as typed (`u never call ;(` is fine). |
| Version | **Required.** `v<major>.<minor>`, as its own segment or at the end of the title. `v1.10` sorts after `v1.9`. |
| Date | Optional `MM-DD-YY` at the end. |
| Variant | Optional `no vox` or `no guitar` (configurable), as a segment or in parentheses. An instrumental is its own track and never replaces the full mix. |
| Prefixes | Sorting junk like `111 ` or `____` is ignored. |

All of these work:
```
111 nova kite - PAPER MOON - v2.0 12-10-26.wav
____NOVA KITE - STATIC HEART v1.4 12-08-26.wav
nova kite - PAPER MOON (no vox) v1.0.wav
```
A name that doesn't parse is **not uploaded**. It's logged as `unuploadable: … (reason)` and listed under
`unsorted` in the catalog, rather than guessed at. Typos can be fixed without renaming files: use
`artist_aliases` and `title_aliases` in the config (see [config.example.yaml](config.example.yaml)).

If you bounce a WAV and an MP3 of the same song together, run with `-twin 10s` (add it to `ProgramArguments` in
`scripts/local.bouncebox.plist`): each bounce then waits 10 seconds for its twin, and only one is uploaded (compressed preferred).
Re-bouncing the same name counts as a new upload, even if the audio is byte-for-byte identical.

---

## The iPhone player

A SwiftUI app with one screen, "Latest bounces". It reads `catalog.json` from your bucket and downloads what's new.

- **Always the newest version.** A new bounce takes over its song's place in the list and is marked NEW. The old file is
  deleted only after the new one is checked.
- **Plays offline and locked,** with lock-screen controls, −5 / +5 second skips, shuffle, and drag to reorder.
- **Syncs** when you open it, when you pull the list down, and hourly while it's on screen. Wi-Fi only by default.
- **Checks every download** (type, exact size, playable, right length) before it shows up as a song.
- **Songs show up in the Files app** under readable names.
- **Only Apple frameworks,** no third-party code, and no permissions beyond background audio. All networking is in one
  file, and its README has checks you can run to confirm that.

---

## Reference

### Config (`~/Library/Application Support/bouncebox/config.yaml`)
| Key | Meaning |
|---|---|
| `artists` | Required. Canonical artist names. |
| `variants` | Variant tags. Default: `no vox`, `no guitar`. |
| `artist_aliases`, `title_aliases` | Typo → canonical spelling. |
| `s3.bucket`, `s3.region`, `s3.profile` | Without a bucket, bounces are parsed and converted but not uploaded. |
| `ntfy.topic`, `ntfy.server` | Without a topic, there are no notifications. The server defaults to `https://ntfy.sh`. |
| `ntfy.hide_names` | `true` says `ready at 22:41` instead of the song name. |
| `ntfy.link_expiry` | How long the tap-to-play link works. Default `15m`, max `168h`. |
| `ntfy.open_player` | `true` makes a tap open the [iPhone player](#the-iphone-player), which then syncs. Hold the notification down for a "Play in Safari" button with the play link. Install the player first: without it, the tap does nothing. |

Unknown keys are an error, so a typo can't be silently ignored.

### Flags
`-dir` (default `~/Music/Logic/Bounces`), `-interval 2s`, `-stable 5s`, `-twin 0`,
`-config`, `-state`, `-catalog` (all in `~/Library/Application Support/bouncebox/`), `-work ~/Library/Caches/bouncebox`,
`-test-notify`.

### Seeing what it's doing
- Log: `~/Library/Logs/bouncebox.log`. Each bounce goes through `new:` → `uploaded` → `notified` → `ready:`.
- Anything stuck or retrying:
  ```sh
  sqlite3 ~/Library/Application\ Support/bouncebox/state.db \
    "select path, status, attempts, last_error from bounces where status not in ('baseline', 'done')"
  ```

### Troubleshooting
| Symptom | Fix |
|---|---|
| `no config at …` | Do step 4. |
| `failed to get shared config profile` | The `[bouncebox]` profile is missing from `~/.aws/credentials`. Re-run `scripts/aws-setup.sh`. |
| S3 `StatusCode: 403` / `301` / `404` | Wrong bucket or a brand-new key (wait a minute) / wrong region / bucket name typo. |
| `unuploadable: … (no known artist)` | Add the artist to `artists:` or `artist_aliases:`. |
| `… (attempt N, retrying in …)` | Offline or S3 unreachable. It keeps retrying, and nothing is dropped. |
| Tapping an old notification does nothing | The link expired (15 min by default). Bounce again or use `-test-notify`. |
| `macOS won't let bouncebox read …` | Add the printed binary path under System Settings > Privacy & Security > Full Disk Access. |

---

## Engineering notes

The interesting part of this project is making a background job that touches files, the network and a phone
**never lose or duplicate a bounce**, on a laptop that sleeps, drops Wi-Fi and reboots.

**Reverse-engineered how Logic writes files.** Before writing detection logic, I traced real bounces with
`fs_usage` and `lsof` ([docs/logic-observations.md](docs/logic-observations.md)). Logic writes straight to the
final filename (no temp file and rename) and holds one read-write descriptor for the whole bounce. Then, about
90 ms after closing, it reopens the file to patch header bytes in place, which leaves the size unchanged and only
moves the mtime. So "ready" means all three of these hold:
- size **and mtime** unchanged for 5s,
- no other process holds it open for **writing** (Logic can keep finished bounces open read-only),
- `afinfo` reads a valid duration.

**Polling instead of fsnotify, on purpose.** kqueue-based watchers hold an open handle on every file in the
folder. Those handles show up in `lsof`, which would confuse the "still being written?" check, and they hit
launchd's 256-file limit as the folder grows. A 2-second `os.ReadDir` poll holds nothing open and still feels
instant.

**A crash-safe pipeline.** Each bounce is a row in SQLite that moves through
`pending → uploaded → cataloged → done`, and each step is saved as it finishes. Every step is **idempotent**,
because a crash can land between a step's effect and its save:
- The random S3 key is saved *before* the upload, so a retry overwrites the same object. No orphans, no duplicates.
- Publishing the catalog and sending the notification are tracked separately, so a retry redoes only what failed.
- A bounce is queued in the same transaction that marks it seen, so it can't be dropped between those two writes.

**Retries that fit a laptop.** Failures back off from 30s, doubling to a 5-minute cap, and a bounce is never given up on.
The daemon detects a wake from sleep by watching for a wall-clock gap between polls. On a wake or restart it
retries everything immediately and **starts the backoff over**, because Wi-Fi is often still reconnecting at
that first attempt.

**Never clobber the phone's library.** The local `catalog.json` is the source of truth. If it's missing, the
daemon rebuilds from the S3 copy. If it can't read that, it refuses to start rather than publish an empty catalog.
Catalog writes are a single S3 PUT, so the phone always sees a whole old or whole new catalog, never half of one.

**Delete last, and check first.** S3 keeps only each track's newest version. A replaced song is queued for deletion
before the catalog forgets it, and deleted once its last tap-to-play link has expired. Right before that, the daemon
re-reads the published catalog and skips anything it still lists. Bouncing an older version number deletes nothing newer.

**Privacy and security by default.**
- The bucket is private, with Block Public Access and SSE encryption. IAM users are least-privilege: the Mac
  can delete songs but not the catalog, and the phone is read-only.
- S3 keys are random, because the key appears in every presigned URL. Links expire in 15 minutes.
- The ntfy topic is sent in the JSON body, so it never appears in a URL or an error message.
- With `hide_names: true`, notifications carry no song names, and a test enforces that.
- No secrets in the repo: AWS keys live in a named profile, and the config file is gitignored.

**Tested like it matters.** The daemon has 107 tests and more test code than production code (about 2.8k vs 2.7k lines).
The player has 75 unit tests, plus 5 UI tests that drive it in the simulator. On the Mac side:
- The watcher runs on a fake clock with injected "busy" and "duration" hooks, so there are no `sleep`-based tests.
- The S3 client is the real AWS SDK v2, pointed at an `httptest` fake.
- Conversion tests run the real `afconvert` and `afinfo`.
- The parser is tested against every real bounce name, anonymized.
- Failure injection checks that a forced failure at each step is retried and finishes after a restart.

**macOS details that bite in production.**
- Tool paths are absolute (`/usr/sbin/lsof`, `/usr/bin/afconvert`) because launchd's PATH is minimal.
- The daemon ignores its own PID in lsof output.
- The LaunchAgent sets `ProcessType: Standard`, because launchd's default throttles CPU and I/O, which slows conversion.
- SQLite is pure Go (`modernc.org/sqlite`), so the build needs no cgo or Xcode toolchain.
- The database runs in WAL mode, so you can query it while the daemon runs.

**Measured on real hardware.** A 42 MB WAV converts to a 5 MB m4a in about 1 second. The phone is notified about
10 seconds after Logic finishes: 5s stability, then convert and upload.

### Layout
```
main.go              flags, config, wiring, poll loop, wake detection
parser/              pure filename → artist/title/variant/version/date (no I/O)
internal/watch/      folder polling, ready detection (lsof/afinfo), WAV+MP3 twin grouping
internal/convert/    afconvert to AAC with a duration check
internal/pipeline/   the per-bounce state machine: convert → upload → catalog → notify
internal/state/      SQLite state and retry queue
internal/store/      S3 (AWS SDK v2) behind an interface, plus an in-memory fake
internal/catalog/    catalog.json, the contract between Mac and phone
internal/notify/     ntfy client
internal/config/     strict YAML config
ios/BounceboxPlayer/ the iPhone player (SwiftUI, XcodeGen)
scripts/             AWS setup, LaunchAgent install
docs/                design plan, Logic write traces, AWS setup, launchd runbook
```
The full design and the reasons behind it are in [docs/PLAN.md](docs/PLAN.md).

---

## Roadmap
- **Notifications from the player itself (APNs)** to replace ntfy, with the app's own icon. Tapping one opens the song
  in the player. This needs a paid Apple Developer account ($99/year), so it's on hold and ntfy stays for now.
- **More playlists:** several of your own, plus smart ones such as "This week" or "Instrumentals".
- **No AWS keys on the phone:** a small Go Lambda that hands out presigned URLs.

## Cost
About 5 MB per song in S3, which comes to cents a month. ntfy.sh is free.
