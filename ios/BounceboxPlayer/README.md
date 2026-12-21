# Bouncebox Player (iPhone)

Step P4 of the player in `docs/PLAN.md`, which completes v1: one screen, "Latest bounces", with real songs. It
fetches the Mac's `catalog.json` from your private S3 bucket and downloads what's new.

## What it does, and doesn't do
- **Syncs** at launch, when you come back to the app, and when you pull the list down. While the app is on screen
  it also checks once an hour; S3 only sends the list again if it changed, so that's a few KB.
  Those checks stop when you leave the app or lock the phone. The list
  opens from what's on the phone; nothing waits for the network.
- **Opens from the Mac's notification**, with `open_player: true` in the Mac's config. The link is `bouncebox://sync`. Any app
  could open it, so the player ignores what the link says and only checks for new songs.
- **Checks every download before using it:** the key is exactly `songs/<32 hex>.m4a` or `.mp3`, S3
  says it's the matching audio type, the size matches the catalog to the byte, iOS can play it, and
  the length is within 1 second. A song that fails is left out, listed in Settings, and tried again next time.
- **Keeps only the newest version of each track.** A new version takes over its track's place in the list once
  it's checked, and only then is the old file deleted. If the old one is in the player, its file stays until a
  sync or launch after the player has moved on.
- **Deletes nothing else.** A track that's gone from the catalog stays, marked "not on Mac". A catalog
  that lost more than half your tracks is ignored, with a warning. A "no vox" bounce is its own track, so it
  never replaces the full mix. Only files written down as replaced are deleted, so a damaged list can't wipe songs.
- **Wi-Fi only**, unless you turn on "Sync over cellular". iOS enforces it, not our code.
- NEW marks versions that arrived during this visit, until you play them. Being away for 10 minutes or more starts a new visit.
- Play, shuffle, tap a row, drag to reorder, −5 / +5, scrubber, lock-screen controls, and playback
  while locked. A song that's playing is never interrupted by a sync.
- **Your songs are in the Files app**, under On My iPhone › Bouncebox, with readable names. (A Mac this iPhone
  trusts can see that folder in Finder too.) Each is a hard link to the player's own copy, so it takes no extra space, and
  renaming or deleting one there can't break the player: it's put back at the next launch or sync. Files you add are left alone.
- Songs are left out of iCloud backups.
- **No third-party code, no permissions** beyond background audio. All networking is in one file.
  You can check all of this yourself, below.

## Connect it to your bucket
You need the four values from `scripts/aws-setup.sh`: the bucket name, the region, and the
**phone's** access key ID and secret (`bouncebox-phone`, read-only). Tap Connect in the app and
enter them. They're saved in the iPhone's Keychain: readable only while the phone is unlocked, never synced
to iCloud, never restored to another device. Don't use the Mac's key: that one can write to the bucket.

## Files
| File | What it is |
|---|---|
| `project.yml` | XcodeGen spec, the source of truth for the Xcode project |
| `Config/App.xcconfig` | bundle ID and signing defaults; includes your `Local.xcconfig` if present |
| `Sources/Catalog.swift` | reads catalog.json: tracks and versions |
| `Sources/SyncModel.swift` | the sync: when it runs, what order, what the status line says |
| `Sources/S3Client.swift` | **all networking**: signed HTTPS GETs to your bucket, no redirects |
| `Sources/S3Signer.swift` | AWS's request signature (SigV4), on Apple's CryptoKit |
| `Sources/BucketSettings.swift`, `Keychain.swift` | your bucket and key: checked, then kept in the Keychain |
| `Sources/SongKey.swift`, `SongCheck.swift` | the download guards |
| `Sources/Library.swift` | the songs on the phone, and `library.json`, which lists them |
| `Sources/Sample.swift`, `FakeS3.swift` | made-up songs from a fake S3, for the tests; not in Release builds |
| `Sources/PlayOrder.swift` | what plays next: list order, shuffle, dragging, where new tracks go |
| `Sources/PlaylistModel.swift` | the playlist: ties the order to the player and saves it |
| `Sources/PlayerModel.swift` | wraps AVPlayer; load, play, pause, skip, seek, scrubbing |
| `Sources/NowPlaying.swift` | lock screen / Control Center info and buttons |
| `Sources/AudioSession.swift` | `.playback` session, phone-call interruptions |
| `Sources/Skip.swift` | skip math: never below 0, never past the end |
| `Sources/TimeFormat.swift` | `m:ss` labels |
| `Sources/PlaylistScreen.swift` | the screen: header, buttons, track list |
| `Sources/TrackRow.swift`, `PlayerCard.swift`, `ScrubBar.swift` | its parts |
| `Sources/SettingsScreen.swift` | bucket and key, cellular switch, storage used, skipped songs |
| `Sources/Theme.swift` | colors |
| `Resources/Assets.xcassets` | app icon, background, cat, button icons, launch color |
| `Art/` | SVG sources of the background, the cat and the app icon's backdrop; `render.sh` bakes them to PNG |
| `Tests/` | Swift Testing unit tests |
| `UITests/` | drives the app in the simulator: connecting, buttons, scrubber, drag to reorder |

Generated and not committed: `BounceboxPlayer.xcodeproj`, `Generated/Info.plist`.
Also not committed: `Config/Local.xcconfig` (your Team ID) and `Resources/test.m4a` (your song).

## Build and test
Needs Xcode (with the iOS platform) and `brew install xcodegen`.
```sh
cd ios/BounceboxPlayer
xcodegen generate     # after any change to project.yml, or after adding/removing files
xcodebuild test -project BounceboxPlayer.xcodeproj -scheme BounceboxPlayer \
  -destination 'platform=iOS Simulator,name=iPhone 16 Pro Max'
# only the quick unit tests: add  -only-testing:BounceboxPlayerTests
open BounceboxPlayer.xcodeproj   # then pick the iPhone 16 Pro Max simulator and press Run
```
Run the UI tests on one simulator with nothing else going on: on a busy Mac the simulated long-press can get
lost, and the drag test fails with the order unchanged.

To run a debug build on made-up songs, with no network or keys, add the launch argument `-sample` (and
`-reset` to start from an empty phone) in the scheme. Your real library and settings aren't touched.

## Verify it yourself
Build a Release copy, then check what's actually in it:
```sh
cd ios/BounceboxPlayer
xcodebuild build -project BounceboxPlayer.xcodeproj -scheme BounceboxPlayer -configuration Release \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath build
APP=build/Build/Products/Release-iphonesimulator/BounceboxPlayer.app

# 1. Networking is in one file. Expect: only Sources/S3Client.swift
grep -rlE 'URLSession\(|import Network|NWConnection|Socket|WKWebView' Sources/
#    The one address it builds. Expect: a single line, "https://\(settings.host)/…"
grep -rn '"https\?:' Sources/
#    That host is always your bucket at Amazon. Expect: ….s3.….amazonaws.com
grep -n 'var host' Sources/BucketSettings.swift

# 2. No third-party packages. Expect: "no packages"
grep -n '^packages:' project.yml || echo "no packages"

# 3. Linked libraries. Expect: every line under /System/Library/ or /usr/lib/ (Apple's own)
otool -L "$APP/BounceboxPlayer"

# 4. Permissions. Expect: UIBackgroundModes => [audio], and "asks for no permissions"
#    (CFBundleURLTypes isn't a permission: it's the bouncebox:// link that lets the notification open the app)
plutil -p Generated/Info.plist
plutil -p Generated/Info.plist | grep -i UsageDescription || echo "asks for no permissions"

# 5. Entitlements. Expect: none (a debug build may show get-task-allow, which lets Xcode debug it)
codesign -d --entitlements - "$APP"

# 6. The test fakes and sample songs aren't in it. Expect: "no fakes"
strings "$APP/BounceboxPlayer" | grep -iE 'FakeS3|samplesample' || echo "no fakes"
ls "$APP" | grep -E 'sample|m4a' || echo "no sample songs"
```
