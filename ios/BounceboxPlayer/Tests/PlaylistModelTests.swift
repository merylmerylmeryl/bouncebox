import AVFoundation
import Foundation
import Testing
@testable import BounceboxPlayer

@MainActor
struct PlaylistModelTests {
    private let defaults = UserDefaults(suiteName: "PlaylistModelTests-\(UUID().uuidString)")!

    /// No file, so the player only reports a problem.
    private func makePlaylist(_ ids: [String]) -> PlaylistModel {
        let playlist = PlaylistModel(defaults: defaults) { _ in nil }
        playlist.update(tracks: ids.map { track($0) })
        return playlist
    }

    private func track(_ id: String, version: String = "1.0", added: TimeInterval = 0) -> Track {
        Track(id: id, artist: "Nova Kite", title: id, versions: [Version(
            id: "\(id)-\(version)", version: version, key: "\(id)-\(version)", duration: 1, bytes: 1,
            added: Date(timeIntervalSince1970: added)
        )])
    }

    @Test func draggedOrderSurvivesARestart() {
        let playlist = makePlaylist(["a", "b", "c", "d"])
        let before = playlist.tracks.map(\.id)
        playlist.move(from: IndexSet(integer: 0), to: 3)
        let after = playlist.tracks.map(\.id)
        #expect(after == [before[1], before[2], before[0], before[3]])
        #expect(makePlaylist(["a", "b", "c", "d"]).tracks.map(\.id) == after)
    }

    @Test func theLoadedSongFollowsTheCurrentTrack() {
        let playlist = makePlaylist(["a", "b"])
        #expect(playlist.player.title == playlist.tracks[0].fullTitle)
        playlist.next()
        #expect(playlist.current == playlist.tracks[1])
        #expect(playlist.player.title == playlist.tracks[1].fullTitle)
        #expect(playlist.player.problem != nil)
    }

    @Test func anEmptyPlaylistCantPlay() {
        let playlist = PlaylistModel(defaults: defaults) { _ in nil }
        playlist.playFromTop()
        playlist.player.togglePlayPause()
        #expect(playlist.current == nil)
        #expect(!playlist.player.wantsToPlay)
    }

    @Test func anArrivalIsReadyToPlayUntilASongWasChosen() {
        let playlist = makePlaylist(["a"])
        playlist.update(tracks: [track("a"), track("b", added: 1)])
        #expect(playlist.current?.id == "b")
        playlist.next()
        #expect(playlist.current?.id == "a")
        playlist.update(tracks: [track("a"), track("b", added: 1), track("c", added: 2)])
        #expect(playlist.tracks.map(\.id) == ["c", "b", "a"])
        #expect(playlist.current?.id == "a")
    }

    @Test func aNewVersionDoesNotInterruptTheSongThatIsPlaying() async throws {
        let song = try TestAudio.silence(seconds: 30)
        let playlist = PlaylistModel(defaults: defaults) { _ in song }
        playlist.update(tracks: [track("a")])
        playlist.playFromTop()
        defer { playlist.player.pause() }
        for _ in 0..<500 where playlist.player.elapsed < 0.3 { try await Task.sleep(for: .milliseconds(10)) }
        try #require(playlist.player.elapsed >= 0.3, "playback didn't start")

        playlist.update(tracks: [track("a", version: "2.0")], newVersionIDs: ["a-2.0"])
        #expect(playlist.player.wantsToPlay)
        #expect(playlist.player.elapsed >= 0.3)
        // The card names what's really playing; the list shows what's next.
        #expect(playlist.current?.newest?.version == "1.0")
        #expect(playlist.tracks.first?.newest?.version == "2.0")
        #expect(playlist.newCount == 1)
        playlist.player.pause()
        playlist.player.play() // still 1.0, so 2.0 hasn't been played
        #expect(playlist.newCount == 1)

        playlist.playFromTop()
        #expect(playlist.current?.newest?.version == "2.0")
        #expect(playlist.newCount == 0)
    }

    @Test func aSongStopsBeingNewOncePlayed() throws {
        let song = try TestAudio.silence(seconds: 30)
        let playlist = PlaylistModel(defaults: defaults) { _ in song }
        defer { playlist.player.pause() }
        func isNew() -> [String: Bool] {
            Dictionary(uniqueKeysWithValues: playlist.tracks.map { ($0.id, playlist.isNew($0)) })
        }
        let tracks = [track("a", added: 2), track("b", added: 1)]
        playlist.update(tracks: tracks, newVersionIDs: ["a-1.0", "b-1.0"])
        playlist.next() // in the player, but not started
        #expect(playlist.current?.id == "b")
        #expect(isNew() == ["a": true, "b": true])

        playlist.player.play() // as the play button and the lock screen do
        #expect(isNew() == ["a": true, "b": false])
        playlist.update(tracks: tracks, newVersionIDs: ["a-1.0", "b-1.0"]) // a sync
        #expect(isNew() == ["a": true, "b": false])

        playlist.previous() // keeps playing
        #expect(playlist.newCount == 0)

        let newer = [track("a", added: 2), track("b", version: "1.1", added: 3)]
        playlist.update(tracks: newer, newVersionIDs: ["a-1.0", "b-1.0", "b-1.1"])
        #expect(isNew() == ["a": false, "b": true])
    }
}
