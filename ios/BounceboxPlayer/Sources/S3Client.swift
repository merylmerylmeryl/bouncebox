import Foundation

/// All of the app's networking. Two kinds of request, both signed GETs over HTTPS to your own
/// bucket: catalog.json, and the songs it lists. Nothing is ever sent but the request itself.
struct S3Client {
    private let settings: BucketSettings
    private let session: URLSession

    /// `protocols` lets the tests stand in for S3.
    init(settings: BucketSettings, allowCellular: Bool, protocols: [AnyClass] = []) {
        let configuration = URLSessionConfiguration.ephemeral // nothing written to disk
        configuration.urlCache = nil
        configuration.httpCookieStorage = nil
        configuration.urlCredentialStorage = nil
        configuration.timeoutIntervalForRequest = 30
        // iOS enforces this one: with it off, no request can leave over cellular.
        configuration.allowsCellularAccess = allowCellular
        if !protocols.isEmpty { configuration.protocolClasses = protocols }
        self.settings = settings
        session = URLSession(configuration: configuration, delegate: RefuseRedirects(), delegateQueue: nil)
    }

    func close() { session.finishTasksAndInvalidate() }

    /// The Mac's list and its ETag, which names this exact content. Given the ETag of a list
    /// we already have, returns nil if it's still the same; S3 then doesn't send it again.
    func catalog(unlessStill known: String? = nil) async throws -> (data: Data, etag: String?)? {
        let (data, response) = try await session.data(for: request("catalog.json", unlessStill: known))
        let http = response as? HTTPURLResponse
        if known != nil, http?.statusCode == 304 { return nil }
        try check(response) { data }
        return (data, http?.value(forHTTPHeaderField: "ETag"))
    }

    /// Downloads to a temporary file, which the caller moves or deletes.
    func download(_ key: SongKey) async throws -> (file: URL, contentType: String?) {
        let (file, response) = try await session.download(for: request(key.path))
        do {
            try check(response) { try? Data(contentsOf: file) }
        } catch {
            try? FileManager.default.removeItem(at: file)
            throw error
        }
        return (file, (response as? HTTPURLResponse)?.value(forHTTPHeaderField: "Content-Type"))
    }

    private func request(_ path: String, unlessStill etag: String? = nil) throws -> URLRequest {
        guard let url = URL(string: "https://\(settings.host)/\(path)") else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        if let etag { request.setValue(etag, forHTTPHeaderField: "If-None-Match") }
        S3Signer.sign(
            &request, accessKeyID: settings.accessKeyID, secret: settings.secret,
            region: settings.region, date: .now
        )
        return request
    }

    private func check(_ response: URLResponse, body: () -> Data?) throws {
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard status != 200 else { return }
        // S3 explains itself in a short XML body: <Error><Code>AccessDenied</Code>…
        let text = body().map { String(decoding: $0.prefix(2048), as: UTF8.self) } ?? ""
        throw S3Error(status: status, code: text.firstMatch(of: /<Code>(\w+)<\/Code>/).map { String($0.1) })
    }
}

/// S3 answers directly. A redirect would send the request somewhere else, so it's an error instead.
private final class RefuseRedirects: NSObject, URLSessionTaskDelegate {
    func urlSession(
        _ session: URLSession, task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest
    ) async -> URLRequest? { nil }
}

struct S3Error: LocalizedError, Equatable {
    var status: Int
    var code: String?

    var errorDescription: String? {
        switch (status, code) {
        case (_, "InvalidAccessKeyId"): "S3 doesn't know this access key ID"
        case (_, "SignatureDoesNotMatch"): "The secret access key is wrong"
        case (_, "RequestTimeTooSkewed"): "The phone's clock is wrong"
        case (_, "NoSuchBucket"): "There's no bucket with that name"
        case (300..<400, _), (_, "AuthorizationHeaderMalformed"): "Wrong region for this bucket"
        case (403, _): "S3 refused access. Check the bucket and keys"
        default: "S3 answered \(status)" + (code.map { " (\($0))" } ?? "")
        }
    }
}
