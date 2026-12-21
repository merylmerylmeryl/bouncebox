/// A bucket key the app is willing to download: exactly "songs/<32 hex>.m4a" or ".mp3", which
/// is all the Mac ever writes. Anything else is skipped. That also makes `fileName` safe to use
/// on the phone: it can't contain a slash or "..".
struct SongKey: Equatable {
    let path: String
    let fileName: String
    /// What S3 must say the file is.
    let contentType: String

    init?(_ key: String) {
        guard let match = key.wholeMatch(of: /songs\/([0-9a-f]{32}\.(m4a|mp3))/) else { return nil }
        path = key
        fileName = String(match.1)
        contentType = match.2 == "mp3" ? "audio/mpeg" : "audio/mp4"
    }
}
