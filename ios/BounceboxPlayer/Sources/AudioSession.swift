import AVFoundation
import os

/// The app's audio session: `.playback`, so audio keeps going when the phone is
/// locked or the ring/silent switch is on (with the Audio background mode in Info.plist).
enum AudioSession {
    private static let log = Logger(subsystem: "local.bouncebox.player", category: "audio")

    /// Called once at launch. Doesn't start any audio.
    static func configure() {
        do {
            try AVAudioSession.sharedInstance().setCategory(.playback, mode: .default)
        } catch {
            log.error("setCategory(.playback) failed: \(error.localizedDescription)")
        }
    }

    /// Called right before playback starts.
    static func activate() {
        do {
            try AVAudioSession.sharedInstance().setActive(true)
        } catch {
            log.error("setActive(true) failed: \(error.localizedDescription)")
        }
    }

    /// Posted when a phone call, alarm or Siri takes over the audio, and again when it ends.
    static let interruptionNotification = AVAudioSession.interruptionNotification

    /// True when an interruption has ended and iOS says playback should pick up again.
    /// (AVPlayer pauses on its own when the interruption begins.)
    static func shouldResume(after note: Notification) -> Bool {
        guard let info = note.userInfo,
              let rawType = info[AVAudioSessionInterruptionTypeKey] as? UInt,
              AVAudioSession.InterruptionType(rawValue: rawType) == .ended,
              let rawOptions = info[AVAudioSessionInterruptionOptionKey] as? UInt
        else { return false }
        return AVAudioSession.InterruptionOptions(rawValue: rawOptions).contains(.shouldResume)
    }
}
