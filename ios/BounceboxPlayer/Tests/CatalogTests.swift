import Foundation
import Testing
@testable import BounceboxPlayer

struct CatalogTests {
    private func decode(date: String = "\"2026-12-17\"", variant: String = "null", added: String) throws -> Track {
        let json = """
        {"updated": "2026-12-18T22:41:00Z", "tracks": [{
          "id": "trk_8bfbee6934a2", "artist": "Nova Kite", "title": "PAPER MOON", "variant": \(variant),
          "versions": [{"id": "ver_1", "version": "3.1", "date": \(date), "key": "songs/ab.m4a",
            "duration": 159.2, "bytes": 5012345, "source": "x.wav", "added": "\(added)"}]
        }], "unsorted": []}
        """
        return try #require(try Catalog.decode(Data(json.utf8)).tracks.first)
    }

    @Test func readsTheMacsFormat() throws {
        let track = try decode(added: "2026-12-18T22:41:00Z")
        #expect(track.id == "trk_8bfbee6934a2")
        #expect(track.variant == nil)
        #expect(track.fullTitle == "PAPER MOON")
        #expect(track.subtitle == "Nova Kite · 12-17-26")
        #expect(track.newest?.version == "3.1")
        #expect(track.newest?.duration == 159.2)
        #expect(track.newest?.key == "songs/ab.m4a")
        #expect(track.newest?.bytes == 5012345)
    }

    @Test func variantAndMissingDate() throws {
        let track = try decode(date: "null", variant: "\"no vox\"", added: "2026-12-18T22:41:00Z")
        #expect(track.fullTitle == "PAPER MOON (no vox)")
        #expect(track.subtitle == "Nova Kite")
    }

    /// Go prints up to nine decimals, and a UTC offset when the time isn't in UTC.
    @Test(arguments: [
        "2026-12-18T22:41:00Z", "2026-12-18T22:41:00.5Z",
        "2026-12-18T22:41:00.123456789Z", "2026-12-18T17:41:00.123456-05:00",
    ])
    func goTimestamps(added: String) throws {
        let whole = try Date("2026-12-18T22:41:00Z", strategy: .iso8601)
        let version = try #require(try decode(added: added).newest)
        #expect(abs(version.added.timeIntervalSince(whole)) < 1)
    }

    @Test func rejectsABadTimestamp() {
        #expect(throws: DecodingError.self) { try decode(added: "yesterday") }
    }
}
