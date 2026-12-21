import Foundation
import os

/// The songs on this phone: audio files plus library.json, which lists them. A song is only in
/// the list once its file has been checked and moved into place.
///
/// Nothing here deletes a song. Files of replaced versions stay until P4 cleans them up.
@MainActor
final class Library {
    struct Song: Codable, Equatable {
        /// Holds one version: the one that's on the phone.
        var track: Track
        /// False once the track is gone from the Mac's catalog. It stays playable.
        var onMac = true
    }

    private struct Index: Codable { var songs: [Song] }

    private(set) var songs: [Song] = []

    private let folder: URL
    /// The folder the Files app shows, or nil for none. See `updateShared`.
    private let shared: URL?
    private var index: URL { folder.appending(path: "library.json") }
    private var files: URL { folder.appending(path: "songs", directoryHint: .isDirectory) }
    /// Downloads that haven't been checked yet.
    private var incoming: URL { folder.appending(path: "incoming", directoryHint: .isDirectory) }

    private static let log = Logger(subsystem: "local.bouncebox.player", category: "library")

    init(folder: URL = .applicationSupportDirectory.appending(path: "Library", directoryHint: .isDirectory), shared: URL? = nil) {
        self.folder = folder
        self.shared = shared
    }

    /// Reads library.json. A song whose file has gone missing is left out, so it's downloaded again.
    func load() {
        try? FileManager.default.removeItem(at: incoming) // left over from a download that was cut off
        guard let data = try? Data(contentsOf: index) else { return }
        defer { updateShared() }
        do {
            songs = try Catalog.decoder().decode(Index.self, from: data).songs.filter { url(for: $0.track) != nil }
        } catch {
            Self.log.error("library.json is unreadable, starting over: \(error)")
        }
    }

    /// The track's audio file, or nil if it isn't on the phone.
    func url(for track: Track) -> URL? {
        guard let key = track.newest.flatMap({ SongKey($0.key) }) else { return nil }
        let url = files.appending(path: key.fileName)
        return FileManager.default.fileExists(atPath: url.path) ? url : nil
    }

    var storageUsed: Int {
        let urls = try? FileManager.default.contentsOfDirectory(at: files, includingPropertiesForKeys: [.fileSizeKey])
        return (urls ?? []).reduce(0) { $0 + ((try? $1.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0) }
    }

    // MARK: Syncing

    struct Plan {
        /// Tracks to download, each with only its newest version. Oldest upload first, because
        /// every new arrival goes on top of the playlist.
        var downloads: [Track] = []
        /// Why some tracks won't be.
        var skipped: [String] = []
    }

    /// Takes in a new catalog, and returns what there is to download. Tracks that are gone
    /// from it are only marked. Throws `SuspiciousCatalog`, changing nothing, if more than half are gone.
    func accept(_ catalog: Catalog) throws -> Plan {
        let listed = Dictionary(catalog.tracks.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let known = songs.filter(\.onMac)
        let lost = known.count { listed[$0.track.id] == nil }
        guard lost * 2 <= known.count else { throw SuspiciousCatalog(lost: lost, known: known.count) }

        var updated = songs
        for i in updated.indices {
            let track = listed[updated[i].track.id]
            updated[i].onMac = track != nil
            // Same file: pick up a corrected spelling or date.
            if let track, let newest = track.newest, newest.key == updated[i].track.newest?.key {
                updated[i].track = track.keepingOnly(newest)
            }
        }
        if updated != songs { try save(updated) }

        var plan = Plan()
        let have = Set(songs.compactMap(\.track.newest?.key))
        for track in listed.values {
            guard let newest = track.newest, !have.contains(newest.key) else { continue }
            if SongKey(newest.key) == nil {
                plan.skipped.append("\(track.fullTitle) v\(newest.version): unexpected file name in the bucket")
            } else {
                plan.downloads.append(track.keepingOnly(newest))
            }
        }
        plan.downloads.sort { ($0.versions[0].added, $0.id) < ($1.versions[0].added, $1.id) }
        plan.skipped.sort()
        return plan
    }

    /// Moves a download to where it can be checked. AVFoundation needs the real file extension.
    func stage(_ file: URL, as key: SongKey) throws -> URL {
        try FileManager.default.createDirectory(at: incoming, withIntermediateDirectories: true)
        let staged = incoming.appending(path: key.fileName)
        try? FileManager.default.removeItem(at: staged)
        try FileManager.default.moveItem(at: file, to: staged)
        return staged
    }

    /// Moves a checked file in and lists it, in place of the track's previous version if there is one.
    func install(_ track: Track, from staged: URL) throws {
        try FileManager.default.createDirectory(at: files, withIntermediateDirectories: true)
        let url = files.appending(path: staged.lastPathComponent)
        // An earlier install that got as far as the file but not the list.
        try? FileManager.default.removeItem(at: url)
        try FileManager.default.moveItem(at: staged, to: url)

        var updated = songs
        if let i = updated.firstIndex(where: { $0.track.id == track.id }) {
            updated[i] = Song(track: track)
        } else {
            updated.append(Song(track: track))
        }
        try save(updated)
    }

    /// Writes the list first, so what's in memory never gets ahead of what's on disk.
    private func save(_ updated: [Song]) throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        // Unreleased music stays out of iCloud backups. It can be downloaded again.
        var folder = folder
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try folder.setResourceValues(values)

        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .custom { date, encoder in
            var container = encoder.singleValueContainer()
            try container.encode(date.formatted(Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
        }
        try encoder.encode(Index(songs: updated)).write(to: index, options: .atomic)
        songs = updated
        updateShared()
    }

    // MARK: The Files app

    /// Lists the songs in the Files app under readable names. Each is a hard link, a second name
    /// for the same file, so it takes no space, and renaming or deleting it there leaves the
    /// player's own copy alone: the link is put back here. Files you add yourself are never touched.
    private func updateShared() {
        guard let shared else { return }
        let manager = FileManager.default
        do {
            try manager.createDirectory(at: shared, withIntermediateDirectories: true)
            var wanted: [String: URL] = [:]
            for song in songs.sorted(by: { $0.track.id < $1.track.id }) {
                guard let file = url(for: song.track) else { continue }
                var name = song.track.fileName(extension: file.pathExtension)
                var copy = 1
                while wanted[name] != nil { // two titles can come out the same, like "a/b" and "a:b"
                    copy += 1
                    name = song.track.fileName(suffix: " \(copy)", extension: file.pathExtension)
                }
                wanted[name] = file
            }

            // Links to our files, whatever they're called now, including ones to replaced versions.
            let ours = Set(try manager.contentsOfDirectory(at: files, includingPropertiesForKeys: nil).compactMap(Self.fileNumber))
            for url in try manager.contentsOfDirectory(at: shared, includingPropertiesForKeys: nil, options: .skipsHiddenFiles) {
                guard let number = Self.fileNumber(url), ours.contains(number) else { continue }
                if wanted[url.lastPathComponent].flatMap(Self.fileNumber) == number {
                    wanted[url.lastPathComponent] = nil // already there
                } else {
                    try manager.removeItem(at: url)
                }
            }
            for (name, file) in wanted {
                var link = shared.appending(path: name)
                guard !manager.fileExists(atPath: link.path) else { continue } // someone else's file
                try manager.linkItem(at: file, to: link)
                var values = URLResourceValues()
                values.isExcludedFromBackup = true
                try link.setResourceValues(values)
            }
        } catch {
            Self.log.error("couldn't update the Files folder: \(error)") // the player doesn't need it
        }
    }

    /// The same for every link to one file.
    private static func fileNumber(_ url: URL) -> Int? {
        (try? FileManager.default.attributesOfItem(atPath: url.path))?[.systemFileNumber] as? Int
    }
}

/// A broken or empty catalog looks like most of the library vanishing.
struct SuspiciousCatalog: LocalizedError, Equatable {
    var lost: Int
    var known: Int
    var errorDescription: String? {
        "Ignored the Mac's list: \(lost) of \(known) songs are missing from it"
    }
}

extension Track {
    /// "Nova Kite - PAPER MOON (no vox) v1.6.m4a", without anything a file name can't have.
    func fileName(suffix: String = "", extension ext: String) -> String {
        let end = " v\(newest?.version ?? "")\(suffix)"
        var name = "\(artist) - \(fullTitle)"
        name = String(name.map { "/:\\".contains($0) || $0.isNewline ? "-" : $0 }.drop { $0 == "." || $0 == " " })
        while name.utf8.count > 200 { name.removeLast() } // the limit is 255 bytes in all
        return (name + end).replacing("/", with: "-") + ".\(ext)"
    }
}

private extension Track {
    func keepingOnly(_ version: Version) -> Track {
        var track = self
        track.versions = [version]
        return track
    }
}
