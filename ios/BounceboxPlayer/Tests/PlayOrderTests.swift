import Foundation
import Testing
@testable import BounceboxPlayer

struct PlayOrderTests {
    @Test func nextAndPreviousGoAround() {
        var order = PlayOrder(playlist: ["a", "b", "c"])
        #expect(order.current == "a")
        order.previous()
        #expect(order.current == "c")
        order.next()
        #expect(order.current == "a")
        order.next()
        #expect(order.current == "b")
    }

    @Test func finishingTheLastSongStops() {
        var order = PlayOrder(playlist: ["a", "b"])
        let movedOn = order.advance()
        #expect(movedOn)
        #expect(order.current == "b")
        let movedPastTheEnd = order.advance()
        #expect(!movedPastTheEnd)
        #expect(order.current == "b")
    }

    @Test func shufflePlaysEveryTrackOnceAndLeavesTheListAlone() {
        let ids = (0..<20).map(String.init)
        var order = PlayOrder(playlist: ids)
        order.startShuffled()
        var played = [order.current]
        while order.advance() { played.append(order.current) }
        #expect(played.count == 20)
        #expect(Set(played) == Set(ids))
        #expect(order.playlist == ids)
    }

    @Test func pickingARowEndsShuffle() {
        var order = PlayOrder(playlist: ["a", "b", "c"])
        order.startShuffled()
        order.pick("b")
        order.next()
        #expect(order.current == "c")
    }

    @Test func playStartsAtTheTopOfTheListOnScreen() {
        var order = PlayOrder(playlist: ["a", "b", "c"])
        order.startShuffled()
        order.move(from: IndexSet(integer: 2), to: 0)
        order.startFromTop()
        #expect(order.current == "c")
        order.next()
        #expect(order.current == "a")
    }

    @Test func movingKeepsTheCurrentTrackAndChangesWhatIsNext() {
        var order = PlayOrder(playlist: ["a", "b", "c"])
        order.move(from: IndexSet(integer: 0), to: 2)
        #expect(order.playlist == ["b", "a", "c"])
        #expect(order.current == "a")
        order.next()
        #expect(order.current == "c")
    }

    @Test func emptyPlaylistDoesNothing() {
        var order = PlayOrder(playlist: [])
        order.next()
        order.startShuffled()
        order.startFromTop()
        let movedOn = order.advance()
        #expect(!movedOn)
        #expect(order.current == nil)
    }

    // MARK: merge

    private func track(_ id: String, added: TimeInterval) -> Track {
        let version = Version(
            id: "v" + id, version: "1.0", key: id, duration: 1, bytes: 1, added: Date(timeIntervalSince1970: added)
        )
        return Track(id: id, artist: "", title: id, versions: [version])
    }

    @Test func firstRunIsLatestUploadFirst() {
        let tracks = [track("a", added: 1), track("b", added: 3), track("c", added: 2)]
        #expect(PlayOrder.merge(saved: [], tracks: tracks) == ["b", "c", "a"])
    }

    @Test func brandNewTracksGoOnTopAndKnownOnesKeepTheirPlaces() {
        // "a" also has a newer upload: a new version doesn't move a track.
        let tracks = [track("a", added: 9), track("b", added: 1), track("c", added: 5), track("d", added: 6)]
        #expect(PlayOrder.merge(saved: ["b", "a"], tracks: tracks) == ["d", "c", "b", "a"])
    }

    @Test func savedTracksMissingFromTheCatalogAreLeftOut() {
        #expect(PlayOrder.merge(saved: ["gone", "a"], tracks: [track("a", added: 1)]) == ["a"])
    }

    @Test func aSyncDuringShuffleKeepsTheSongAndPlaysArrivalsLast() {
        let tracks = (0..<5).map { track("\($0)", added: Double($0)) }
        var order = PlayOrder(playlist: tracks.map(\.id))
        order.startShuffled()
        let current = order.current
        order.update(tracks: tracks + [track("new", added: 9)], saved: order.playlist)
        #expect(order.current == current)
        #expect(order.playlist.first == "new")
        #expect(order.shuffled?.last == "new")
        #expect(order.shuffled?.count == 6)
    }
}
