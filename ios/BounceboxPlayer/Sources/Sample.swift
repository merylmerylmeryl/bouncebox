#if DEBUG
import AVFoundation

/// Debug builds only; not compiled into a Release build. `-sample` on the launch command line
/// runs the whole app on made-up songs, with `FakeS3` in place of the network. Real settings
/// and the real library aren't touched. `-reset` starts it from an empty phone.
@MainActor
enum Sample {
    static var isRequested: Bool { CommandLine.arguments.contains("-sample") }

    static func app() -> (PlaylistModel, SyncModel) {
        let suite = "sample"
        let defaults = UserDefaults(suiteName: suite)!
        let folder = URL.applicationSupportDirectory.appending(path: "SampleLibrary", directoryHint: .isDirectory)
        let shared = URL.documentsDirectory.appending(path: "Sample", directoryHint: .isDirectory)
        if CommandLine.arguments.contains("-reset") {
            try? FileManager.default.removeItem(at: shared)
            defaults.removePersistentDomain(forName: suite)
            try? FileManager.default.removeItem(at: folder)
        }
        let settings = try! BucketSettings(
            bucket: "sample", region: "us-east-1", accessKeyID: "AKIASAMPLESAMPLE", secret: "samplesamplesample"
        )
        let store = MemoryStore(CommandLine.arguments.contains("-disconnected") ? nil : settings)
        FakeS3.serve(objects(), at: settings.host)

        let library = Library(folder: folder, shared: shared)
        let playlist = PlaylistModel(defaults: defaults) { library.url(for: $0) }
        return (playlist, SyncModel(
            library: library, playlist: playlist, store: store, defaults: defaults, protocols: [FakeS3.self]
        ))
    }

    /// sample-catalog.json with every song being the bundled test.m4a, at its real size and length.
    private static func objects() -> [String: FakeS3.Object] {
        guard let catalogURL = Bundle.main.url(forResource: "sample-catalog", withExtension: "json"),
              var catalog = try? JSONSerialization.jsonObject(with: Data(contentsOf: catalogURL)) as? [String: Any],
              var tracks = catalog["tracks"] as? [[String: Any]],
              let songURL = Bundle.main.url(forResource: "test", withExtension: "m4a"),
              let song = try? Data(contentsOf: songURL),
              let audio = try? AVAudioFile(forReading: songURL)
        else {
            assertionFailure("sample-catalog.json or test.m4a is missing or unreadable")
            return [:]
        }
        var objects: [String: FakeS3.Object] = [:]
        for i in tracks.indices {
            var versions = tracks[i]["versions"] as! [[String: Any]]
            versions[0]["bytes"] = song.count
            versions[0]["duration"] = Double(audio.length) / audio.processingFormat.sampleRate
            tracks[i]["versions"] = versions
            objects[versions[0]["key"] as! String] = .init(body: song, contentType: "audio/mp4")
        }
        catalog["tracks"] = tracks
        objects["catalog.json"] = .init(
            body: try! JSONSerialization.data(withJSONObject: catalog), contentType: "application/json"
        )
        return objects
    }
}

/// Settings that last as long as the app runs.
final class MemoryStore: SettingsStore {
    private var settings: BucketSettings?
    init(_ settings: BucketSettings?) { self.settings = settings }
    func load() -> BucketSettings? { settings }
    func save(_ settings: BucketSettings) { self.settings = settings }
    func delete() { settings = nil }
}
#endif
