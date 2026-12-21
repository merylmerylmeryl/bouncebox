import AVFoundation
import Combine
import Observation

/// Plays one song at a time, and keeps the screen, the lock screen and Control Center in
/// step. `PlaylistModel` decides which song that is.
///
/// `isPlaying` follows the player's real state (`timeControlStatus`) rather than a flag
/// set by our buttons, so a phone call, unplugged headphones or a lock-screen tap all
/// keep the play/pause button right.
@MainActor
@Observable
final class PlayerModel {
    private(set) var title = ""
    private(set) var artist = ""
    private(set) var isPlaying = false
    /// Where playback is, in seconds. Updated 4 times a second while playing.
    private(set) var elapsed: Double = 0
    /// nil until the file's duration has loaded.
    private(set) var duration: Double?
    /// Why the current song can't play (no file, or it won't open). nil when all is well.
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
    /// Events from the current song only. Replaced on every load, so a late event from
    /// the previous song can't act on this one.
    @ObservationIgnored private var itemSubscriptions = Set<AnyCancellable>()
    /// The song ran out while a finger was on the scrubber; settled on release.
    @ObservationIgnored private var finishedWhileScrubbing = false

    /// Where the latest seek is going, until it lands. AVPlayer reports the old position
    /// until then, so showing its reports would make the scrubber jump back and forth.
    @ObservationIgnored private var seekTarget: Double?
    /// Counts seeks, so one that was overtaken by a newer one can't end it.
    @ObservationIgnored private var seekCount = 0

    /// The position to act on: where we're headed if a seek is under way.
    private var position: Double { seekTarget ?? player.currentTime().seconds }

    /// Called whenever playback starts or resumes, from the screen, the lock screen or by itself.
    @ObservationIgnored var onPlay: (() -> Void)?
    /// Called when a song plays to its end.
    @ObservationIgnored var onFinish: (() -> Void)?

    /// True from the moment play is asked for. `isPlaying` catches up a moment later.
    var wantsToPlay: Bool { player.timeControlStatus != .paused }

    init() {
        observePlayer()
        nowPlaying.connect(to: self)
    }

    /// Switches to another song, at the start. Doesn't start playback by itself.
    /// `url` is nil if there is no file.
    func load(title: String, artist: String, url: URL?) {
        self.title = title
        self.artist = artist
        elapsed = 0
        duration = nil
        problem = nil
        isScrubbing = false
        finishedWhileScrubbing = false
        seekTarget = nil
        seekCount += 1
        itemSubscriptions.removeAll()

        guard let url else {
            player.replaceCurrentItem(with: nil)
            problem = "This song's file is missing."
            return
        }
        let item = AVPlayerItem(url: url)
        observe(item)
        player.replaceCurrentItem(with: item)
        publishNowPlaying(elapsed: 0)
        Task { await loadDuration(of: item) }
    }

    // MARK: Controls (screen and lock screen)

    func play() {
        guard problem == nil, player.currentItem != nil else { return }
        // At the end, play starts the song over.
        if let duration, elapsed >= duration - 0.1 {
            seek(to: 0)
        }
        AudioSession.activate()
        player.play()
        onPlay?()
    }

    func pause() {
        player.pause()
    }

    func togglePlayPause() {
        isPlaying ? pause() : play()
    }

    func skip(by delta: Double) {
        guard !isScrubbing else { return }
        seek(to: Skip.target(from: position, by: delta, duration: duration))
    }

    /// Exact seek (zero tolerance), clamped to the song, so a skip is exactly 5.00 s.
    func seek(to seconds: Double) {
        guard problem == nil else { return }
        let target = Skip.target(from: seconds, by: 0, duration: duration)
        elapsed = target
        seekTarget = target
        seekCount += 1
        let thisSeek = seekCount
        player.seek(
            to: CMTime(seconds: target, preferredTimescale: 600),
            toleranceBefore: .zero,
            toleranceAfter: .zero
        ) { [weak self] _ in
            // Through the main queue, so position reports already waiting there are ignored too.
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    guard let self, self.seekCount == thisSeek else { return }
                    self.seekTarget = nil
                }
            }
        }
        publishNowPlaying(elapsed: target)
    }

    func beginScrubbing() {
        scrubTime = elapsed
        isScrubbing = true
    }

    func endScrubbing() {
        // Changing songs mid-drag ends the drag.
        guard isScrubbing else { return }
        isScrubbing = false
        seek(to: scrubTime)
        if finishedWhileScrubbing {
            finishedWhileScrubbing = false
            if let duration, elapsed >= duration - 0.1 { onFinish?() } else { play() }
        }
    }

    // MARK: Player events

    private func observePlayer() {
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

        NotificationCenter.default.publisher(for: AudioSession.interruptionNotification)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] note in
                if AudioSession.shouldResume(after: note) { self?.play() }
            }
            .store(in: &subscriptions)
    }

    private func observe(_ item: AVPlayerItem) {
        item.publisher(for: \.status)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] status in
                if status == .failed { self?.problem = "This file won't play. Is it a real audio file?" }
            }
            .store(in: &itemSubscriptions)

        NotificationCenter.default.publisher(for: AVPlayerItem.didPlayToEndTimeNotification, object: item)
            .receive(on: DispatchQueue.main)
            .sink { [weak self] _ in self?.reachedEnd() }
            .store(in: &itemSubscriptions)
    }

    private func loadDuration(of item: AVPlayerItem) async {
        let result: Result<Double, Error>
        do {
            result = .success(try await item.asset.load(.duration).seconds)
        } catch {
            result = .failure(error)
        }
        // Another song may have been loaded in the meantime.
        guard player.currentItem === item else { return }
        switch result {
        case .success(let seconds):
            if seconds.isFinite, seconds > 0 { duration = seconds }
        case .failure(let error):
            problem = "This file won't open: \(error.localizedDescription)"
        }
        publishNowPlaying(elapsed: elapsed)
    }

    private func tick(_ seconds: Double) {
        guard !isScrubbing, seekTarget == nil, seconds.isFinite else { return }
        elapsed = Skip.target(from: seconds, by: 0, duration: duration)
    }

    private func statusChanged(_ status: AVPlayer.TimeControlStatus) {
        // Waiting to play counts as playing: the user asked for it.
        isPlaying = status != .paused
        publishNowPlaying(elapsed: position)
    }

    private func reachedEnd() {
        if let duration { elapsed = duration }
        publishNowPlaying(elapsed: elapsed)
        if isScrubbing { finishedWhileScrubbing = true } else { onFinish?() }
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
