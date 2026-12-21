import Foundation

/// catalog.json, the contract with the Mac (format in docs/PLAN.md). Only the fields
/// the app uses are read; anything else in the file is ignored.
struct Catalog: Decodable {
    var tracks: [Track]

    static func decode(_ data: Data) throws -> Catalog {
        try decoder().decode(Catalog.self, from: data)
    }

    /// Also reads the phone's own library.json, which holds the same tracks.
    static func decoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let text = try decoder.singleValueContainer().decode(String.self)
            // Go writes fractional seconds only when there are some.
            let whole = Date.ISO8601FormatStyle()
            let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
            if let date = (try? whole.parse(text)) ?? (try? fractional.parse(text)) { return date }
            throw DecodingError.dataCorrupted(
                .init(codingPath: decoder.codingPath, debugDescription: "not a date: \(text)")
            )
        }
        return decoder
    }
}

/// One song in one variant. "PAPER MOON" and "PAPER MOON (no vox)" are separate tracks.
struct Track: Codable, Identifiable, Equatable {
    var id: String
    var artist: String
    var title: String
    /// "no vox", "no guitar", or nil for the main mix.
    var variant: String?
    /// Newest first.
    var versions: [Version]

    var newest: Version? { versions.first }

    /// For the lock screen, which has no room for a tag: "PAPER MOON (no vox)".
    var fullTitle: String {
        variant.map { "\(title) (\($0))" } ?? title
    }

    /// "Nova Kite · 12-17-26", or only the artist when the bounce name had no date.
    var subtitle: String {
        newest?.shortDate.map { "\(artist) · \($0)" } ?? artist
    }
}

struct Version: Codable, Identifiable, Equatable {
    var id: String
    /// "3.1"
    var version: String
    /// "2026-12-17", or nil if the bounce name had no date.
    var date: String?
    /// Where the file is in the bucket: "songs/<32 hex>.m4a". Every upload gets its own.
    var key: String
    /// Seconds.
    var duration: Double
    /// The file's exact size.
    var bytes: Int
    /// When the Mac uploaded it.
    var added: Date

    /// "12-17-26", the way it's written in the bounce name.
    var shortDate: String? {
        guard let parts = date?.split(separator: "-"), parts.count == 3 else { return date }
        return "\(parts[1])-\(parts[2])-\(parts[0].suffix(2))"
    }
}
