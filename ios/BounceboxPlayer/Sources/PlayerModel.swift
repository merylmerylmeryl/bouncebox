import AVFoundation
import Combine
import Observation

/// Plays one file, and keeps the screen, the lock screen and Control Center in step.
///
/// `isPlaying` follows the player's real state (`timeControlStatus`) rather than a flag
/// set by our buttons, so a phone call, unplugged headphones or a lock-screen tap all
/// keep the play/pause button right.
@MainActor
@Observable
final class PlayerModel {
    private(set) var title: String
    private(set) var artist = ""
    private(set) var isPlaying = false
    /// Where playback is, in seconds. Updated 4 times a second while playing.
    private(set) var elapsed: Double = 0
    /// nil until the file's duration has loaded.
    private(set) var duration: Double?
    /// Why there's nothing to play (file not bundled, or it won't open). nil when all is well.
    private(set) var problem: String?

    /// True while a finger is on the scrubber. The player then leaves `elapsed` alone
    /// and seeks once, on release.
    private(set) var isScrubbing = false
    /// The scrubber's position while dragging.
    var scrubTime: Double = 0

    /// What the scrubber and the elapsed label show.
    var displayTime: Double { isScrubbing ? scrubTime : elapsed }

    @ObservationIgnored private let player = AVPlayer()
    @ObservationIgnored private let nowPlaying = NowPlaying()
    @ObservationIgnored private var timeObserver: Any?
    @ObservationIgnored private var subscriptions = Set<AnyCancellable>()

    /// `url` is the bundled song, or nil if it wasn't bundled.
    init(url: URL?) {
        title = url?.deletingPathExtension().lastPathComponent ?? "test"
        guard let url else {
            problem = "test.m4a isn't in the app. Add it to Resources/, run xcodegen generate, and rebuild."
            return
        }
        let item = AVPlayerItem(url: url)
        player.replaceCurrentItem(with: item)
        observe(item)
        nowPlaying.connect(to: self)
        Task { await load(item.asset) }
    }

    // MARK: Controls (screen and lock screen)

    func play() {
        guard problem == nil else { return }
        // At the end, play starts the song over.
        if let duration, player.currentTime().seconds >= duration - 0.1 {
            seek(to: 0)
        }
        AudioSession.activate()
        player.play()
    }

    func pause() {
        player.pause()
    }

    func togglePlayPause() {
        isPlaying ? pause() : play()
    }

    func skip(by delta: Double) {
        guard !isScrubbing else { return }
        seek(to: Skip.target(from: player.currentTime().seconds, by: delta, duration: duration))
    }

    /// Exact seek (zero tolerance), clamped to the song, so a skip is exactly 5.00 s.
    func seek(to seconds: Double) {
        guard problem == nil else { return }
        let target = Skip.target(from: seconds, by: 0, duration: duration)
        elapsed = target
        player.seek(
            to: CMTime(seconds: target, preferredTimescale: 600),
            toleranceBefore: .zero,
            toleranceAfter: .zero
        )
        publishNowPlaying(elapsed: target)
    }

    func beginScrubbing() {
        scrubTime = elapsed
        isScrubbing = true
    }

    func endScrubbing() {
        isScrubbing = false
        seek(to: scrubTime)
    }

    // MARK: Player events

    private func observe(_ item: AVPlayerItem) {
        timeObserver = player.addPeriodicTimeObserver(
            forInterval: CMTime(value: 1, timescale: 4),
            queue: .main
        ) { [weak self] time in
            MainActor.assumeIsolated { self?.tick(time.seconds) }
        }

        player.publisher(for: \.timeControlStatus)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] status in self?.statusChanged(status) }
            .store(in: &subscriptions)

        item.publisher(for: \.status)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] status in
                if status == .failed { self?.problem = "test.m4a won't play. Is it a real audio file?" }
            }
            .store(in: &subscriptions)

        NotificationCenter.default.publisher(for: AVPlayerItem.didPlayToEndTimeNotification, object: item)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] _ in self?.reachedEnd() }
            .store(in: &subscriptions)

        NotificationCenter.default.publisher(for: AudioSession.interruptionNotification)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] note in
                if AudioSession.shouldResume(after: note) { self?.play() }
            }
            .store(in: &subscriptions)
    }

    private func load(_ asset: AVAsset) async {
        do {
            let seconds = try await asset.load(.duration).seconds
            if seconds.isFinite, seconds > 0 { duration = seconds }

            let metadata = try await asset.load(.commonMetadata)
            if let value = try await text(.commonIdentifierTitle, in: metadata) { title = value }
            if let value = try await text(.commonIdentifierArtist, in: metadata) { artist = value }
        } catch {
            problem = "test.m4a won't open: \(error.localizedDescription)"
        }
        publishNowPlaying(elapsed: elapsed)
    }

    private func text(_ id: AVMetadataIdentifier, in metadata: [AVMetadataItem]) async throws -> String? {
        guard let item = AVMetadataItem.metadataItems(from: metadata, filteredByIdentifier: id).first,
              let value = try await item.load(.stringValue),
              !value.isEmpty
        else { return nil }
        return value
    }

    private func tick(_ seconds: Double) {
        guard !isScrubbing, seconds.isFinite else { return }
        elapsed = Skip.target(from: seconds, by: 0, duration: duration)
    }

    private func statusChanged(_ status: AVPlayer.TimeControlStatus) {
        // Waiting to play counts as playing: the user asked for it.
        isPlaying = status != .paused
        publishNowPlaying(elapsed: player.currentTime().seconds)
    }

    private func reachedEnd() {
        if let duration { elapsed = duration }
        publishNowPlaying(elapsed: elapsed)
    }

    private func publishNowPlaying(elapsed: Double) {
        guard problem == nil else { return }
        nowPlaying.update(
            title: title,
            artist: artist,
            duration: duration,
            elapsed: elapsed.isFinite ? elapsed : 0,
            rate: player.rate
        )
    }
}
