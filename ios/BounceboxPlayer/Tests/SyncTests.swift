import Foundation
import Testing
@testable import BounceboxPlayer

/// The real sync, library and player, with `FakeS3` in place of the network.
@MainActor
struct SyncTests {
    private let settings: BucketSettings
    private let folder: URL
    private let shared: URL
    private let defaults: UserDefaults
    private let song: Data
    nonisolated private static let songLength = 3.0

    init() throws {
        let id = UUID().uuidString.lowercased()
        settings = try BucketSettings(
            bucket: "test-\(id)", region: "us-east-1", accessKeyID: "AKIAIOSFODNN7EXAMPLE", secret: "secretsecretsecret"
        )
        folder = FileManager.default.temporaryDirectory.appending(path: "library-\(id)", directoryHint: .isDirectory)
        shared = FileManager.default.temporaryDirectory.appending(path: "shared-\(id)", directoryHint: .isDirectory)
        defaults = UserDefaults(suiteName: "SyncTests-\(id)")!
        let file = try TestAudio.silence(seconds: Self.songLength)
        song = try Data(contentsOf: file)
        try FileManager.default.removeItem(at: file)
    }

    // MARK: Helpers

    /// A phone, as it is after a launch: same folder and defaults, nothing in memory.
    private struct Phone {
        let library: Library
        let playlist: PlaylistModel
        let sync: SyncModel
        @MainActor var titles: [String] { playlist.tracks.map { "\($0.fullTitle) v\($0.newest!.version)" } }
    }

    private func launch() -> Phone {
        let library = Library(folder: folder, shared: shared)
        let playlist = PlaylistModel(defaults: defaults) { library.url(for: $0) }
        let sync = SyncModel(
            library: library, playlist: playlist, store: MemoryStore(settings),
            defaults: defaults, protocols: [FakeS3.self]
        )
        sync.opened()
        return Phone(library: library, playlist: playlist, sync: sync)
    }

    fileprivate struct Bounce {
        var title: String
        var variant: String?
        var version = "1.0"
        /// Hours since some start: when the Mac uploaded it.
        var hour = 0
        var bytes: Int?
        var duration = SyncTests.songLength
        var key: String?

        var trackID: String { "trk_\(title)_\(variant ?? "")" }
        var objectKey: String {
            let hex = "\(trackID)\(version)".utf8.map { String(format: "%02x", $0) }.joined()
            return key ?? "songs/\(String((hex + String(repeating: "0", count: 32)).prefix(32))).m4a"
        }
    }

    private func upload(_ bounces: [Bounce], replacing objects: [String: FakeS3.Object] = [:]) throws {
        let tracks: [[String: Any]] = bounces.map { bounce in
            ["id": bounce.trackID, "artist": "Nova Kite", "title": bounce.title,
             "variant": bounce.variant ?? NSNull(),
             "versions": [[
                 "id": "ver_\(bounce.trackID)\(bounce.version)", "version": bounce.version, "date": "2026-12-17",
                 "key": bounce.objectKey, "duration": bounce.duration, "bytes": bounce.bytes ?? song.count,
                 "added": Date(timeIntervalSince1970: Double(bounce.hour) * 3600).ISO8601Format(),
             ] as [String: Any]]]
        }
        var all = ["catalog.json": FakeS3.Object(
            // Sorted, so the same bounces give the same bytes, and so the same ETag.
            body: try JSONSerialization.data(withJSONObject: ["tracks": tracks], options: .sortedKeys),
            contentType: "application/json"
        )]
        for bounce in bounces { all[bounce.objectKey] = .init(body: song, contentType: "audio/mp4") }
        FakeS3.serve(all.merging(objects) { $1 }, at: settings.host)
    }

    private var songRequests: [String] { FakeS3.requests(at: settings.host).filter { $0 != "catalog.json" } }

    // MARK: The normal case

    @Test func fillsAnEmptyPhoneLatestOnTopAndStaysPlayableOffline() async throws {
        try upload([Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 3), Bounce(title: "c", hour: 2)])
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.sync.status == .synced)
        #expect(phone.sync.problems.isEmpty)
        #expect(phone.titles == ["b v1.0", "c v1.0", "a v1.0"])
        #expect(phone.playlist.newCount == 0) // a first fill isn't news
        #expect(phone.playlist.current?.title == "b")
        #expect(phone.playlist.player.problem == nil)
        #expect(phone.sync.storageUsed == 3 * song.count)

        FakeS3.serve(["catalog.json": .init(error: .notConnectedToInternet)], at: settings.host)
        let offline = launch()
        #expect(offline.titles == phone.titles) // before any sync
        await offline.sync.sync()
        #expect(offline.sync.status == .offline)
        #expect(offline.titles == phone.titles)
        #expect(offline.playlist.tracks.allSatisfy { offline.library.url(for: $0) != nil })
    }

    @Test func downloadsNothingTwice() async throws {
        try upload([Bounce(title: "a"), Bounce(title: "b")])
        let phone = launch()
        await phone.sync.sync()
        await phone.sync.sync()
        await launch().sync.sync()
        #expect(songRequests.count == 2)
    }

    @Test func aNewVersionTakesTheTracksPlaceAndIsMarkedNew() async throws {
        try upload([Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2), Bounce(title: "c", hour: 3)])
        let phone = launch()
        await phone.sync.sync()
        try upload([
            Bounce(title: "a", hour: 1), Bounce(title: "b", version: "1.1", hour: 9), Bounce(title: "c", hour: 3),
        ])
        await phone.sync.sync()
        #expect(phone.titles == ["c v1.0", "b v1.1", "a v1.0"])
        #expect(phone.playlist.tracks.map(phone.playlist.isNew) == [false, true, false])
        #expect(launch().titles == phone.titles)
    }

    @Test func aNoVoxVersionIsItsOwnTrack() async throws {
        try upload([Bounce(title: "a", hour: 1)])
        let phone = launch()
        await phone.sync.sync()
        try upload([Bounce(title: "a", hour: 1), Bounce(title: "a", variant: "no vox", version: "2.0", hour: 2)])
        await phone.sync.sync()
        #expect(phone.titles == ["a (no vox) v2.0", "a v1.0"])
        #expect(try songFiles() == [Bounce(title: "a"), Bounce(title: "a", variant: "no vox", version: "2.0")].files)
    }

    @Test func newBadgesLastForTheVisit() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        try upload([Bounce(title: "a"), Bounce(title: "b", hour: 1)])
        await phone.sync.sync()
        #expect(phone.playlist.newCount == 1)

        let now = Date.now
        phone.sync.closed(at: now)
        phone.sync.opened(at: now + 60) // a quick look at another app
        #expect(phone.playlist.newCount == 1)
        phone.sync.closed(at: now + 60)
        phone.sync.opened(at: now + 3600)
        #expect(phone.playlist.newCount == 0)
    }

    // MARK: Checking while the app is open

    @Test func aCheckBringsInANewSong() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        try upload([Bounce(title: "a"), Bounce(title: "b", hour: 1)])
        await phone.sync.check()
        #expect(phone.titles == ["b v1.0", "a v1.0"])
        #expect(phone.playlist.newCount == 1)
        #expect(phone.sync.status == .synced)
    }

    @Test func anUnchangedListIsntSentAgain() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        for _ in 0..<3 { await phone.sync.check() }
        #expect(FakeS3.unchangedCount(at: settings.host) == 3)
        #expect(songRequests.count == 1)
        #expect(phone.sync.status == .synced)
        await phone.sync.sync() // a real sync always reads it
        #expect(FakeS3.unchangedCount(at: settings.host) == 3)
    }

    /// Otherwise a bad file would be downloaded at every check.
    @Test func aCheckDoesntRetryASkippedSong() async throws {
        let bad = Bounce(title: "bad")
        try upload([bad], replacing: [bad.objectKey: .init(body: Data("oops".utf8), contentType: "audio/mp4")])
        let phone = launch()
        await phone.sync.sync()
        await phone.sync.check()
        #expect(songRequests.count == 1)
        #expect(phone.sync.problems.count == 1)
        await phone.sync.sync()
        #expect(songRequests.count == 2)
    }

    @Test func aCheckPicksUpAfterALostConnection() async throws {
        let (a, b) = (Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2))
        try upload([a, b], replacing: [b.objectKey: .init(error: .networkConnectionLost)])
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.sync.status == .offline)
        try upload([a, b])
        await phone.sync.check()
        #expect(phone.titles == ["b v1.0", "a v1.0"])
        #expect(phone.sync.status == .synced)

        FakeS3.serve(["catalog.json": .init(error: .notConnectedToInternet)], at: settings.host)
        await phone.sync.check()
        #expect(phone.sync.status == .offline)
        try upload([a, b])
        await phone.sync.check() // nothing new, but online again
        #expect(phone.sync.status == .synced)
        #expect(FakeS3.unchangedCount(at: settings.host) == 1)
    }

    @Test func aSyncDuringACheckIsStillARealSync() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        async let check: Void = phone.sync.check()
        async let sync: Void = phone.sync.sync()
        _ = await (check, sync)
        let lists = FakeS3.requests(at: settings.host).count { $0 == "catalog.json" }
        #expect(lists - FakeS3.unchangedCount(at: settings.host) == 2)
    }

    @Test func keepsCheckingUntilTheAppIsLeft() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        let checking = Task { await phone.sync.checkWhileOpen(every: .milliseconds(10)) }
        try upload([Bounce(title: "a"), Bounce(title: "b", hour: 1)])
        for _ in 0..<500 where phone.titles.count < 2 { try await Task.sleep(for: .milliseconds(10)) }
        #expect(phone.titles == ["b v1.0", "a v1.0"])
        checking.cancel()
        await checking.value // returns, so it has stopped
        let count = FakeS3.requests(at: settings.host).count
        try await Task.sleep(for: .milliseconds(100))
        #expect(FakeS3.requests(at: settings.host).count == count)
    }

    // MARK: Deleting replaced versions

    private func songFiles() throws -> Set<String> {
        Set(try FileManager.default.contentsOfDirectory(atPath: folder.appending(path: "songs").path))
    }

    @Test func aReplacedVersionsFileIsDeleted() async throws {
        let b = Bounce(title: "b", hour: 2)
        try upload([Bounce(title: "a", hour: 1), b])
        let phone = launch()
        await phone.sync.sync()
        let next = Bounce(title: "a", version: "1.1", hour: 3)
        try upload([next, b])
        await phone.sync.sync()
        #expect(phone.titles == ["b v1.0", "a v1.1"])
        #expect(try songFiles() == [next, b].files)
        #expect(phone.sync.storageUsed == 2 * song.count)
        #expect(launch().titles == phone.titles)
    }

    @Test func theVersionInThePlayerIsKeptUntilThePlayerMovesOn() async throws {
        let (old, next) = (Bounce(title: "a"), Bounce(title: "a", version: "1.1", hour: 1))
        try upload([old])
        let phone = launch()
        await phone.sync.sync()
        phone.playlist.playFromTop()
        for _ in 0..<500 where phone.playlist.player.elapsed == 0 { try await Task.sleep(for: .milliseconds(10)) }
        phone.playlist.player.pause()
        try #require(phone.playlist.player.elapsed > 0, "playback didn't start")

        try upload([next])
        await phone.sync.sync()
        #expect(phone.titles == ["a v1.1"])
        #expect(phone.playlist.current?.newest?.version == "1.0")
        #expect(try songFiles() == [old, next].files)
        #expect(try sharedNames() == ["Nova Kite - a v1.1.m4a"])

        phone.playlist.playFromTop()
        phone.playlist.player.pause()
        await phone.sync.sync()
        #expect(phone.playlist.current?.newest?.version == "1.1")
        #expect(try songFiles() == [next].files)
    }

    /// The app was closed while the old version was still in the player.
    @Test func aFileLeftBehindIsDeletedAtTheNextLaunch() async throws {
        let (old, next) = (Bounce(title: "a"), Bounce(title: "a", version: "1.1", hour: 1))
        try upload([old])
        let phone = launch()
        await phone.sync.sync()
        phone.playlist.playFromTop()
        try upload([next])
        await phone.sync.sync()
        phone.playlist.player.pause()
        try #require(try songFiles() == [old, next].files)

        #expect(launch().titles == ["a v1.1"])
        #expect(try songFiles() == [next].files)
        #expect(try sharedNames() == ["Nova Kite - a v1.1.m4a"])
    }

    @Test func goingBackToAnEarlierVersionKeepsItsFile() async throws {
        let (first, second) = (Bounce(title: "a"), Bounce(title: "a", version: "1.1", hour: 1))
        try upload([first])
        let phone = launch()
        await phone.sync.sync()
        phone.playlist.playFromTop() // so 1.0's file is still waiting to be deleted
        try upload([second])
        await phone.sync.sync()
        try upload([first])
        await phone.sync.sync()
        phone.playlist.player.pause()
        #expect(phone.titles == ["a v1.0"])
        #expect(try songFiles() == [first].files)
        #expect(launch().titles == ["a v1.0"])
        #expect(try songFiles() == [first].files)
    }

    @Test func aDamagedListDeletesNothing() async throws {
        let all = [Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2)]
        try upload(all)
        await launch().sync.sync()
        try Data("{\"songs\": [".utf8).write(to: folder.appending(path: "library.json"))
        try upload([all[1]])
        let phone = launch()
        #expect(try songFiles() == all.files)
        await phone.sync.sync()
        #expect(phone.titles == ["b v1.0"])
        #expect(launch().titles == ["b v1.0"])
        #expect(try songFiles() == all.files)
    }

    @Test func readsAListFromBeforeReplacedFilesWereDeleted() async throws {
        try upload([Bounce(title: "a")])
        await launch().sync.sync()
        let index = folder.appending(path: "library.json")
        var list = try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: index)) as? [String: Any])
        #expect(list.removeValue(forKey: "replaced") != nil)
        try JSONSerialization.data(withJSONObject: list).write(to: index)
        #expect(launch().titles == ["a v1.0"])
    }

    // MARK: The Files app

    private func sharedNames() throws -> [String] {
        try FileManager.default.contentsOfDirectory(atPath: shared.path).sorted()
    }

    @Test func filesShowsTheNewestVersionsByName() async throws {
        try upload([Bounce(title: "a/b", hour: 1), Bounce(title: "c", variant: "no vox", hour: 2)])
        let phone = launch()
        await phone.sync.sync()
        #expect(try sharedNames() == ["Nova Kite - a-b v1.0.m4a", "Nova Kite - c (no vox) v1.0.m4a"])
        let link = shared.appending(path: "Nova Kite - a-b v1.0.m4a")
        #expect(try Data(contentsOf: link) == song)
        #expect(try link.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup == true)

        try upload([Bounce(title: "a/b", version: "1.1", hour: 3), Bounce(title: "c", variant: "no vox", hour: 2)])
        await phone.sync.sync()
        #expect(try sharedNames() == ["Nova Kite - a-b v1.1.m4a", "Nova Kite - c (no vox) v1.0.m4a"])
    }

    @Test func titlesThatComeOutTheSameBothShow() async throws {
        try upload([Bounce(title: "a/b", hour: 1), Bounce(title: "a:b", hour: 2)])
        await launch().sync.sync()
        #expect(try sharedNames() == ["Nova Kite - a-b v1.0 2.m4a", "Nova Kite - a-b v1.0.m4a"])
    }

    @Test func changesMadeInFilesCantBreakThePlayer() async throws {
        try upload([Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2)])
        await launch().sync.sync()
        let names = try sharedNames()
        try FileManager.default.removeItem(at: shared.appending(path: names[0]))
        try FileManager.default.moveItem(at: shared.appending(path: names[1]), to: shared.appending(path: "mine.m4a"))
        try Data("notes".utf8).write(to: shared.appending(path: "lyrics.txt"))

        let phone = launch()
        #expect(phone.playlist.tracks.allSatisfy { phone.library.url(for: $0) != nil })
        #expect(try sharedNames() == names + ["lyrics.txt"])
        #expect(try Data(contentsOf: shared.appending(path: "lyrics.txt")) == Data("notes".utf8))
    }

    @Test func fileNamesAreSafe() {
        func name(_ title: String) -> String {
            Track(id: "t", artist: "..Nova", title: title, versions: [
                Version(id: "v", version: "1.0", key: "k", duration: 1, bytes: 1, added: .now),
            ]).fileName(extension: "m4a")
        }
        #expect(name("u never call ;(") == "Nova - u never call ;( v1.0.m4a")
        #expect(name("../../x:y") == "Nova - ..-..-x-y v1.0.m4a")
        #expect(name(String(repeating: "é", count: 300)).utf8.count <= 255)
    }

    // MARK: Bad downloads

    @Test(arguments: ["truncated", "wrong type", "not audio", "wrong length", "missing"])
    func aBadDownloadNeverShowsUpAndIsRetried(kind: String) async throws {
        let good = Bounce(title: "good", hour: 1)
        var bad = Bounce(title: "bad", hour: 2)
        var object = FakeS3.Object(body: song, contentType: "audio/mp4")
        switch kind {
        case "truncated": object.body = song.prefix(song.count / 2)
        case "wrong type": object.contentType = "text/html"
        case "not audio": object.body = Data(repeating: 7, count: song.count)
        case "wrong length": bad.duration = Self.songLength + 5
        default: object = .init(status: 403, body: Data("<Error><Code>AccessDenied</Code></Error>".utf8))
        }
        try upload([good, bad], replacing: [bad.objectKey: object])
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.titles == ["good v1.0"])
        #expect(phone.sync.status == .synced)
        #expect(phone.sync.problems.count == 1)
        #expect(phone.sync.problems.first?.hasPrefix("bad v1.0: ") == true)
        #expect(phone.sync.storageUsed == song.count)
        #expect(launch().titles == ["good v1.0"])

        try upload([good, Bounce(title: "bad", hour: 2)])
        await phone.sync.sync()
        #expect(phone.titles == ["bad v1.0", "good v1.0"])
        #expect(phone.sync.problems.isEmpty)
    }

    @Test func aBadNewVersionLeavesTheOldOneInPlace() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        let next = Bounce(title: "a", version: "1.1", hour: 1)
        try upload([next], replacing: [next.objectKey: .init(body: Data("oops".utf8), contentType: "audio/mp4")])
        await phone.sync.sync()
        #expect(phone.titles == ["a v1.0"])
        #expect(phone.library.url(for: phone.playlist.tracks[0]) != nil)
        #expect(try songFiles() == [Bounce(title: "a")].files)
    }

    @Test func neverAsksForAnUnexpectedKey() async throws {
        try upload([Bounce(title: "a", key: "songs/../secrets.txt"), Bounce(title: "b")])
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.titles == ["b v1.0"])
        #expect(phone.sync.problems.count == 1)
        #expect(songRequests == [Bounce(title: "b").objectKey])
    }

    @Test func losingTheConnectionKeepsWhatArrived() async throws {
        let second = Bounce(title: "b", hour: 2)
        try upload([Bounce(title: "a", hour: 1), second], replacing: [second.objectKey: .init(error: .networkConnectionLost)])
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.sync.status == .offline)
        #expect(launch().titles == ["a v1.0"])
    }

    @Test func aMissingFileIsDownloadedAgain() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        try FileManager.default.removeItem(at: #require(phone.library.url(for: phone.playlist.tracks[0])))
        let next = launch()
        #expect(next.titles.isEmpty)
        await next.sync.sync()
        #expect(next.titles == ["a v1.0"])
    }

    // MARK: Bad catalogs

    @Test func aTrackGoneFromTheCatalogStaysAndIsMarked() async throws {
        try upload([Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2)])
        let phone = launch()
        await phone.sync.sync()
        try upload([Bounce(title: "b", hour: 2)]) // half gone, not more
        await phone.sync.sync()
        #expect(phone.sync.status == .synced)
        #expect(phone.titles == ["b v1.0", "a v1.0"])
        #expect(phone.playlist.tracks.map(phone.playlist.isOnMac) == [true, false])
        #expect(phone.playlist.tracks.allSatisfy { phone.library.url(for: $0) != nil })

        try upload([Bounce(title: "a", hour: 1), Bounce(title: "b", hour: 2)])
        await phone.sync.sync()
        #expect(phone.playlist.tracks.map(phone.playlist.isOnMac) == [true, true])
    }

    @Test func aCatalogThatLostMostTracksIsIgnored() async throws {
        let all = ["a", "b", "c"].enumerated().map { Bounce(title: $1, hour: $0) }
        try upload(all)
        let phone = launch()
        await phone.sync.sync()
        for remaining in [[], [Bounce(title: "d", hour: 9)], [all[0], Bounce(title: "d", hour: 9)]] {
            try upload(remaining)
            await phone.sync.sync()
            #expect(phone.sync.status == .failed(
                "Ignored the Mac's list: \(remaining.first?.title == "a" ? 2 : 3) of 3 songs are missing from it"
            ))
            #expect(phone.titles == ["c v1.0", "b v1.0", "a v1.0"])
            #expect(phone.playlist.tracks.allSatisfy(phone.playlist.isOnMac))
            #expect(try songFiles() == all.files)
        }
    }

    @Test func anUnreadableCatalogChangesNothing() async throws {
        try upload([Bounce(title: "a")])
        let phone = launch()
        await phone.sync.sync()
        FakeS3.serve(["catalog.json": .init(body: Data("{\"tracks\": [".utf8))], at: settings.host)
        await phone.sync.sync()
        #expect(phone.sync.status == .failed("The Mac's list couldn't be read"))
        #expect(phone.titles == ["a v1.0"])
    }

    // MARK: S3 says no

    @Test(arguments: [
        ("InvalidAccessKeyId", "S3 doesn't know this access key ID"),
        ("SignatureDoesNotMatch", "The secret access key is wrong"),
        ("AccessDenied", "S3 refused access. Check the bucket and keys"),
    ])
    func explainsARefusal(code: String, message: String) async {
        FakeS3.serve(
            ["catalog.json": .init(status: 403, body: Data("<Error><Code>\(code)</Code></Error>".utf8))],
            at: settings.host
        )
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.sync.status == .failed(message))
    }

    /// A redirect could send the signed request to another server.
    @Test func neverFollowsARedirect() async throws {
        let elsewhere = "elsewhere-\(settings.bucket)"
        FakeS3.serve(["catalog.json": .init(body: Data("{\"tracks\": []}".utf8))], at: elsewhere)
        FakeS3.serve(
            ["catalog.json": .init(status: 301, headers: ["Location": "https://\(elsewhere)/catalog.json"])],
            at: settings.host
        )
        let phone = launch()
        await phone.sync.sync()
        #expect(phone.sync.status == .failed("Wrong region for this bucket"))
        #expect(FakeS3.requests(at: elsewhere).isEmpty)
    }

    @Test func withoutSettingsItAsksForNothing() async {
        let phone = launch()
        phone.sync.disconnect()
        await phone.sync.sync()
        #expect(phone.sync.status == .notConnected)
        #expect(FakeS3.requests(at: settings.host).isEmpty)
    }

    @Test func cellularIsOffByDefault() {
        #expect(!launch().sync.allowCellular)
    }
}

private extension [SyncTests.Bounce] {
    /// What their files are called on the phone.
    var files: Set<String> { Set(map { String($0.objectKey.dropFirst("songs/".count)) }) }
}
