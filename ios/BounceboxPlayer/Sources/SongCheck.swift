import AVFoundation

/// The checks a download must pass before it joins the library.
enum SongCheck {
    enum Failure: LocalizedError, Equatable {
        case wrongType(String?)
        case wrongSize(got: Int, expected: Int)
        case notPlayable
        case wrongDuration(got: Double, expected: Double)

        var errorDescription: String? {
            switch self {
            case .wrongType(let type): "not the expected kind of file (\(type ?? "no type"))"
            case .wrongSize(let got, let expected): "incomplete: \(got) of \(expected) bytes"
            case .notPlayable: "not a playable audio file"
            case .wrongDuration(let got, let expected):
                "wrong length: \(TimeFormat.clock(got)) instead of \(TimeFormat.clock(expected))"
            }
        }
    }

    static func run(on file: URL, contentType: String?, key: SongKey, version: Version) async throws {
        guard contentType == key.contentType else { throw Failure.wrongType(contentType) }
        let size = try file.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
        guard size == version.bytes else { throw Failure.wrongSize(got: size, expected: version.bytes) }

        let asset = AVURLAsset(url: file)
        guard let (playable, duration) = try? await asset.load(.isPlayable, .duration),
              playable, duration.seconds.isFinite
        else { throw Failure.notPlayable }
        guard abs(duration.seconds - version.duration) <= 1 else {
            throw Failure.wrongDuration(got: duration.seconds, expected: version.duration)
        }
    }
}
