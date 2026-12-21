import Foundation
import Observation
import os

/// Brings the phone in line with the Mac's catalog: fetch the list, download what's new one
/// song at a time, check each file, then show it. Playback never waits for any of it.
@MainActor
@Observable
final class SyncModel {
    enum Status: Equatable {
        case starting
        /// No bucket or keys entered yet.
        case notConnected
        case checking
        case downloading(Int, of: Int)
        case synced
        case waitingForWiFi
        case offline
        case failed(String)
    }

    private(set) var status = Status.starting
    /// Songs the last sync skipped, and why. They're tried again at the next one.
    private(set) var problems: [String] = []
    private(set) var storageUsed = 0
    /// Without the secret, which never goes back on screen.
    private(set) var connection: (bucket: String, region: String, accessKeyID: String)?

    var allowCellular: Bool {
        didSet {
            guard allowCellular != oldValue else { return }
            defaults.set(allowCellular, forKey: Self.cellularKey)
            // Turning it off also stops a download that's under way.
            Task { await restart() }
        }
    }

    @ObservationIgnored private let library: Library
    @ObservationIgnored private let playlist: PlaylistModel
    @ObservationIgnored private let store: SettingsStore
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let protocols: [AnyClass]

    /// Versions that arrived during this visit, for the NEW badge.
    @ObservationIgnored private var newVersionIDs: Set<String> = []
    @ObservationIgnored private var isLoaded = false
    @ObservationIgnored private var leftAt: Date?
    @ObservationIgnored private var running: Task<Void, Never>?
    @ObservationIgnored private var runAgain = false
    /// The ETag of the last list that was worked through to the end, so `check` can tell if it's new.
    @ObservationIgnored private var doneETag: String?

    private static let cellularKey = "allowCellular"
    /// Coming back sooner than this is still the same visit, so NEW badges stay.
    private static let sameVisit: TimeInterval = 10 * 60
    private static let log = Logger(subsystem: "local.bouncebox.player", category: "sync")

    init(
        library: Library,
        playlist: PlaylistModel,
        store: SettingsStore,
        defaults: UserDefaults = .standard,
        protocols: [AnyClass] = []
    ) {
        self.library = library
        self.playlist = playlist
        self.store = store
        self.defaults = defaults
        self.protocols = protocols
        allowCellular = defaults.bool(forKey: Self.cellularKey)
    }

    // MARK: When to sync

    /// The app came on screen: at launch, or back from the background. Shows the library
    /// straight away; the caller then syncs.
    func opened(at now: Date = .now) {
        if !isLoaded {
            isLoaded = true
            library.load()
            showLibrary()
        } else if let leftAt, now.timeIntervalSince(leftAt) >= Self.sameVisit {
            newVersionIDs = []
            showLibrary()
        }
        leftAt = nil
    }

    func closed(at now: Date = .now) {
        leftAt = now
    }

    /// Returns when the sync is done. If one is already running, another follows it.
    func sync() async {
        if let running {
            runAgain = true
            return await running.value
        }
        await run(quietly: false)
    }

    /// Checks for new songs until cancelled, for while the app is on screen.
    func checkWhileOpen(every interval: Duration = .seconds(60 * 60)) async {
        while (try? await Task.sleep(for: interval)) != nil { await check() }
    }

    /// A light sync: does nothing, and shows nothing, unless the Mac's list has changed. So skipped
    /// songs aren't downloaded over and over; they wait for a real sync or a new list.
    func check() async {
        guard running == nil, connection != nil else { return }
        await run(quietly: true)
    }

    private func run(quietly: Bool) async {
        runAgain = false // here, not in the task: `sync` can ask for another before the task starts
        // Its own task: pull-to-refresh cancels its caller's when the list redraws.
        let task = Task {
            await syncOnce(quietly: quietly)
            while runAgain, !Task.isCancelled {
                runAgain = false
                await syncOnce(quietly: false) // only `sync` asks for another
            }
            running = nil
        }
        running = task
        await task.value
    }

    private func restart() async {
        running?.cancel()
        await running?.value
        await sync()
    }

    // MARK: Settings

    func connect(_ settings: BucketSettings) throws {
        try store.save(settings)
        Task { await restart() }
    }

    /// Fills in the saved secret when the settings are saved without retyping it.
    var savedSecret: String? { store.load()?.secret }

    /// Forgets the bucket and keys. The songs stay.
    func disconnect() {
        store.delete()
        Task { await restart() }
    }

    // MARK: -

    private func syncOnce(quietly: Bool) async {
        let settings = store.load()
        connection = settings.map { ($0.bucket, $0.region, $0.accessKeyID) }
        guard let settings else {
            problems = []
            status = .notConnected
            return
        }

        if !quietly { status = .checking }
        let client = S3Client(settings: settings, allowCellular: allowCellular, protocols: protocols)
        defer { client.close() }
        // Filling an empty phone isn't news.
        let isFirstFill = library.songs.isEmpty
        do {
            guard let (data, etag) = try await client.catalog(unlessStill: quietly ? doneETag : nil) else {
                if status != .synced { status = .synced } // back online, and nothing new
                return
            }
            doneETag = nil
            let plan = try library.accept(try Catalog.decode(data))
            showLibrary()
            problems = plan.skipped
            for (i, track) in plan.downloads.enumerated() {
                status = .downloading(i + 1, of: plan.downloads.count)
                do {
                    try await download(track, from: client)
                } catch let error as URLError {
                    throw error // no connection: the rest would fail too
                } catch {
                    problems.append("\(track.fullTitle) v\(track.versions[0].version): \(error.localizedDescription)")
                    Self.log.error("skipped \(track.versions[0].key): \(error.localizedDescription)")
                    continue
                }
                if !isFirstFill { newVersionIDs.insert(track.versions[0].id) }
                showLibrary()
            }
            doneETag = etag
            status = .synced
        } catch {
            // Cancelled means a restart is coming, which sets its own status.
            guard !Task.isCancelled else { return }
            status = Self.status(for: error)
            Self.log.error("sync stopped: \(error)")
        }
    }

    private func download(_ track: Track, from client: S3Client) async throws {
        let version = track.versions[0]
        guard let key = SongKey(version.key) else { return } // `accept` only plans good ones
        let (file, contentType) = try await client.download(key)
        let staged = try library.stage(file, as: key)
        defer { try? FileManager.default.removeItem(at: staged) } // gone already if installed
        try await SongCheck.run(on: staged, contentType: contentType, key: key, version: version)
        try library.install(track, from: staged)
    }

    private func showLibrary() {
        playlist.update(
            tracks: library.songs.map(\.track),
            newVersionIDs: newVersionIDs,
            notOnMac: Set(library.songs.filter { !$0.onMac }.map(\.track.id))
        )
        // After the playlist has moved on to the new versions, where it can.
        library.deleteReplaced(except: playlist.current)
        storageUsed = library.storageUsed
    }

    static func status(for error: Error) -> Status {
        switch error {
        case let error as URLError where error.networkUnavailableReason == .cellular:
            .waitingForWiFi
        case let error as URLError:
            switch error.code {
            case .notConnectedToInternet, .networkConnectionLost, .dataNotAllowed: .offline
            case .cannotFindHost: .failed("Can't find S3. Check the region")
            default: .failed("Couldn't reach S3")
            }
        case is DecodingError:
            .failed("The Mac's list couldn't be read")
        default:
            .failed(error.localizedDescription)
        }
    }
}
