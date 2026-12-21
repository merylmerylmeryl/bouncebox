import MediaPlayer

/// Lock screen and Control Center: what's playing, and the buttons that control it.
@MainActor
final class NowPlaying {
    /// Wires the system's remote commands to `player`. Called once.
    func connect(to player: PlayerModel) {
        let center = MPRemoteCommandCenter.shared()

        center.playCommand.addTarget { [weak player] _ in
            MainActor.assumeIsolated { player?.play() }
            return .success
        }
        center.pauseCommand.addTarget { [weak player] _ in
            MainActor.assumeIsolated { player?.pause() }
            return .success
        }
        center.togglePlayPauseCommand.addTarget { [weak player] _ in
            MainActor.assumeIsolated { player?.togglePlayPause() }
            return .success
        }

        // ⟲5 / ⟳5. iOS shows these in place of previous/next track, which stay off.
        let interval = [NSNumber(value: Skip.interval)]
        center.skipBackwardCommand.preferredIntervals = interval
        center.skipForwardCommand.preferredIntervals = interval
        center.skipBackwardCommand.addTarget { [weak player] _ in
            MainActor.assumeIsolated { player?.skip(by: -Skip.interval) }
            return .success
        }
        center.skipForwardCommand.addTarget { [weak player] _ in
            MainActor.assumeIsolated { player?.skip(by: Skip.interval) }
            return .success
        }
        center.nextTrackCommand.isEnabled = false
        center.previousTrackCommand.isEnabled = false

        // Dragging the lock-screen scrubber.
        center.changePlaybackPositionCommand.addTarget { [weak player] event in
            guard let position = (event as? MPChangePlaybackPositionCommandEvent)?.positionTime else {
                return .commandFailed
            }
            MainActor.assumeIsolated { player?.seek(to: position) }
            return .success
        }
    }

    /// Call on load, play, pause, seek and end. Not needed every tick: iOS advances
    /// the elapsed time itself from `rate`.
    func update(title: String, artist: String, duration: Double?, elapsed: Double, rate: Float) {
        var info: [String: Any] = [
            MPMediaItemPropertyTitle: title,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: elapsed,
            MPNowPlayingInfoPropertyPlaybackRate: Double(rate),
            MPNowPlayingInfoPropertyMediaType: MPNowPlayingInfoMediaType.audio.rawValue,
        ]
        if !artist.isEmpty { info[MPMediaItemPropertyArtist] = artist }
        if let duration { info[MPMediaItemPropertyPlaybackDuration] = duration }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = info
    }
}
