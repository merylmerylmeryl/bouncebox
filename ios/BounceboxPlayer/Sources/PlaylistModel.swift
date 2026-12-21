import Foundation
import Observation

/// "Latest bounces": the tracks, their order, and which one is playing.
@MainActor
@Observable
final class PlaylistModel {
    let player = PlayerModel()

    private var order = PlayOrder(playlist: [])
    private var tracksByID: [Track.ID: Track] = [:]
    private var newVersionIDs: Set<String> = []
    /// Versions played since launch. Kept apart from `newVersionIDs`, which every sync sets again.
    private var playedVersionIDs: Set<String> = []
    private var notOnMac: Set<Track.ID> = []
    /// What's in the player. While it plays, a sync may already have put a newer version of
    /// it in the list; that one is used the next time the track is started.
    private(set) var current: Track?

    /// True once a button or a row chose the song. Until then the top of the list is
    /// ready to play, so a bounce that just arrived is one tap away.
    @ObservationIgnored private var userChose = false
    @ObservationIgnored private let songURL: (Track) -> URL?
    @ObservationIgnored private let defaults: UserDefaults

    private static let orderKey = "playlistOrder"

    /// Empty until the first `update`.
    init(defaults: UserDefaults = .standard, songURL: @escaping (Track) -> URL?) {
        self.defaults = defaults
        self.songURL = songURL
        player.onFinish = { [weak self] in self?.songFinished() }
        player.onPlay = { [weak self] in self?.songStarted() }
    }

    /// Shows the library as it is now. Never interrupts a song that has been started.
    func update(tracks: [Track], newVersionIDs: Set<String> = [], notOnMac: Set<Track.ID> = []) {
        let playable = tracks.filter { $0.newest != nil }
        tracksByID = Dictionary(playable.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        self.newVersionIDs = newVersionIDs
        self.notOnMac = notOnMac

        let saved = order.playlist.isEmpty ? defaults.stringArray(forKey: Self.orderKey) ?? [] : order.playlist
        order.update(tracks: playable, saved: saved)
        saveOrder()

        guard !player.wantsToPlay, player.elapsed == 0 else { return }
        if !userChose { order.startFromTop() }
        let track = order.current.flatMap { tracksByID[$0] }
        if track?.id != current?.id || track?.newest?.key != current?.newest?.key { loadCurrent() }
    }

    // MARK: What the screen shows

    var tracks: [Track] { order.playlist.compactMap { tracksByID[$0] } }
    var newCount: Int { tracks.count(where: isNew) }

    /// Arrived during this visit and not played yet.
    func isNew(_ track: Track) -> Bool {
        track.newest.map { newVersionIDs.contains($0.id) && !playedVersionIDs.contains($0.id) } ?? false
    }

    /// Gone from the Mac's catalog, but still here and playable.
    func isOnMac(_ track: Track) -> Bool { !notOnMac.contains(track.id) }

    // MARK: Controls

    func playFromTop() {
        play { $0.startFromTop() }
    }

    func shuffle() {
        play { $0.startShuffled() }
    }

    func pick(_ track: Track) {
        play { $0.pick(track.id) }
    }

    func next() {
        changeTrack { $0.next() }
    }

    func previous() {
        changeTrack { $0.previous() }
    }

    func move(from source: IndexSet, to destination: Int) {
        order.move(from: source, to: destination)
        saveOrder()
    }

    // MARK: -

    private func play(_ choose: (inout PlayOrder) -> Void) {
        userChose = true
        choose(&order)
        loadCurrent()
        player.play()
    }

    /// Next and previous keep playing if a song was playing, and stay paused if not.
    private func changeTrack(_ change: (inout PlayOrder) -> Void) {
        let wasPlaying = player.wantsToPlay
        userChose = true
        change(&order)
        loadCurrent()
        if wasPlaying { player.play() }
    }

    /// `current`, not the list's version: resuming an old version doesn't make the new one played.
    private func songStarted() {
        if let id = current?.newest?.id { playedVersionIDs.insert(id) }
    }

    private func songFinished() {
        guard order.advance() else { return }
        loadCurrent()
        player.play()
    }

    private func loadCurrent() {
        current = order.current.flatMap { tracksByID[$0] }
        guard let current else { return }
        player.load(title: current.fullTitle, artist: current.artist, url: songURL(current))
    }

    /// An empty list isn't saved: it's a library that hasn't loaded, not an order.
    private func saveOrder() {
        if !order.playlist.isEmpty { defaults.set(order.playlist, forKey: Self.orderKey) }
    }
}
