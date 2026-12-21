import SwiftUI // for move(fromOffsets:toOffset:)

/// Which track comes next. Holds track IDs only, so it can be tested without audio.
struct PlayOrder {
    /// The order on screen, which dragging changes.
    private(set) var playlist: [Track.ID]
    private(set) var current: Track.ID?
    /// The order being played while shuffling. The list on screen doesn't change.
    private(set) var shuffled: [Track.ID]?

    init(playlist: [Track.ID]) {
        self.playlist = playlist
        current = playlist.first
    }

    private var queue: [Track.ID] { shuffled ?? playlist }

    mutating func startFromTop() {
        shuffled = nil
        current = playlist.first
    }

    mutating func startShuffled() {
        shuffled = playlist.shuffled()
        current = shuffled?.first
    }

    /// A tapped row. Playback carries on down the list from there.
    mutating func pick(_ id: Track.ID) {
        guard playlist.contains(id) else { return }
        shuffled = nil
        current = id
    }

    /// The next and previous buttons go around at the ends.
    mutating func next() { step(by: 1) }
    mutating func previous() { step(by: -1) }

    /// When a song finishes. False (and no change) after the last one, so playback stops.
    mutating func advance() -> Bool {
        guard let current, current != queue.last else { return false }
        next()
        return true
    }

    /// Dragging a row. The current track stays current wherever it lands.
    mutating func move(from source: IndexSet, to destination: Int) {
        playlist.move(fromOffsets: source, toOffset: destination)
    }

    /// A sync changed the library. Known tracks keep their places, the current one stays
    /// current, and tracks new to a shuffle play at its end.
    mutating func update(tracks: [Track], saved: [Track.ID]) {
        playlist = Self.merge(saved: saved, tracks: tracks)
        if let old = shuffled {
            shuffled = old.filter(playlist.contains) + playlist.filter { !old.contains($0) }
        }
        if current.map(playlist.contains) != true { current = queue.first }
    }

    private mutating func step(by delta: Int) {
        let queue = queue
        guard let current, let index = queue.firstIndex(of: current) else { return }
        self.current = queue[(index + delta + queue.count) % queue.count]
    }

    /// The saved order applied to a catalog: known tracks keep their places, and tracks
    /// that aren't in it yet go on top, latest upload first.
    static func merge(saved: [Track.ID], tracks: [Track]) -> [Track.ID] {
        let known = Set(saved)
        let brandNew = tracks
            .filter { !known.contains($0.id) }
            .sorted { ($0.newest?.added ?? .distantPast) > ($1.newest?.added ?? .distantPast) }
            .map(\.id)
        let present = Set(tracks.map(\.id))
        return brandNew + saved.filter(present.contains)
    }
}
