# Bouncebox Player (iPhone)

Step P1 of the player in `docs/PLAN.md`: play one bundled song, with background
audio and lock-screen controls. No styling yet.

## What it does, and doesn't do
- Plays `Resources/test.m4a` with play/pause, a draggable scrubber, −5 / +5 second
  buttons and elapsed / total time.
- Keeps playing when the phone is locked (`.playback` audio session + the Audio
  background mode). The lock screen and Control Center show the song, with ⟲5 / ⟳5
  buttons and a scrubber.
- **No networking code, no third-party code, no permissions** beyond background audio.
  Only Apple frameworks: SwiftUI, AVFoundation, MediaPlayer, Combine. You can check all of
  this yourself, below.

## Files
| File | What it is |
|---|---|
| `project.yml` | XcodeGen spec, the source of truth for the Xcode project |
| `Config/App.xcconfig` | bundle ID and signing defaults; includes your `Local.xcconfig` if present |
| `Sources/PlayerModel.swift` | wraps AVPlayer; play, pause, skip, seek, scrubbing |
| `Sources/NowPlaying.swift` | lock screen / Control Center info and buttons |
| `Sources/AudioSession.swift` | `.playback` session, phone-call interruptions |
| `Sources/Skip.swift` | skip math: never below 0, never past the end |
| `Sources/TimeFormat.swift` | `m:ss` labels |
| `Sources/PlayerView.swift` | the screen |
| `Tests/` | Swift Testing tests for `Skip` and `TimeFormat` |

Generated and not committed: `BounceboxPlayer.xcodeproj`, `Generated/Info.plist`.
Also not committed: `Config/Local.xcconfig` (your Team ID) and `Resources/test.m4a` (your song).

## Build and test
Needs Xcode (with the iOS platform) and `brew install xcodegen`.
```sh
cd ios/BounceboxPlayer
xcodegen generate     # after any change to project.yml, or after adding/removing files
xcodebuild test -project BounceboxPlayer.xcodeproj -scheme BounceboxPlayer \
  -destination 'platform=iOS Simulator,name=iPhone 16 Pro Max'
open BounceboxPlayer.xcodeproj   # then pick the iPhone 16 Pro Max simulator and press Run
```

## Verify it yourself
Build a Release copy, then check what's actually in it:
```sh
cd ios/BounceboxPlayer
xcodebuild build -project BounceboxPlayer.xcodeproj -scheme BounceboxPlayer -configuration Release \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath build
APP=build/Build/Products/Release-iphonesimulator/BounceboxPlayer.app

# 1. No networking code. Expect: "no networking code"
grep -rnE 'URLSession|import Network|NWConnection|Socket|WKWebView|https?:' Sources/ || echo "no networking code"

# 2. No third-party packages. Expect: "no packages"
grep -n '^packages:' project.yml || echo "no packages"

# 3. Linked libraries. Expect: every line under /System/Library/ or /usr/lib/ (Apple's own)
otool -L "$APP/BounceboxPlayer"

# 4. Permissions. Expect: UIBackgroundModes => [audio], and "asks for no permissions"
plutil -p Generated/Info.plist
plutil -p Generated/Info.plist | grep -i UsageDescription || echo "asks for no permissions"

# 5. Entitlements. Expect: none (a debug build may show get-task-allow, which lets Xcode debug it)
codesign -d --entitlements - "$APP"
```
