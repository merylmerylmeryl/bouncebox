#if DEBUG
import Foundation
import Synchronization

/// Debug builds only: answers the app's requests from memory, for the tests and `Sample`.
/// Like S3, it refuses a request that isn't signed.
final class FakeS3: URLProtocol, @unchecked Sendable {
    struct Object {
        var status = 200
        var body = Data()
        var contentType = "application/xml"
        var headers: [String: String] = [:]
        /// Fails the request instead of answering.
        var error: URLError.Code?
    }

    /// By host, so tests that run at the same time can each have a bucket.
    private static let buckets = Mutex<[String: [String: Object]]>([:])
    private static let requested = Mutex<[String: [String]]>([:])

    static func serve(_ objects: [String: Object], at host: String) {
        buckets.withLock { $0[host] = objects }
    }

    /// The keys asked for so far.
    static func requests(at host: String) -> [String] {
        requested.withLock { $0[host] ?? [] }
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let url = request.url!
        let host = url.host()!
        let key = String(url.path().dropFirst())
        Self.requested.withLock { $0[host, default: []].append(key) }

        let isSigned = request.value(forHTTPHeaderField: "Authorization")?.hasPrefix("AWS4-HMAC-SHA256 ") == true
        // The phone's key can't list the bucket, so S3 says "denied" for a missing file too.
        let denied = Object(status: 403, body: Data("<Error><Code>AccessDenied</Code></Error>".utf8))
        let object = isSigned ? Self.buckets.withLock { $0[host]?[key] } ?? denied : denied
        if let code = object.error {
            client?.urlProtocol(self, didFailWithError: URLError(code))
            return
        }

        var headers = object.headers
        headers["Content-Type"] = object.contentType
        let response = HTTPURLResponse(url: url, statusCode: object.status, httpVersion: "HTTP/1.1", headerFields: headers)!
        if let location = object.headers["Location"], let target = URL(string: location) {
            client?.urlProtocol(self, wasRedirectedTo: URLRequest(url: target), redirectResponse: response)
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: object.body)
        client?.urlProtocolDidFinishLoading(self)
    }
}
#endif
