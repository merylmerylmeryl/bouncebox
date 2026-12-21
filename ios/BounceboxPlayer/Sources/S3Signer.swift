import CryptoKit
import Foundation

/// Signs a GET request with AWS Signature Version 4, so S3 knows it comes from the holder of
/// the phone's read-only key. The secret itself is never sent. The steps are AWS's own:
/// https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
enum S3Signer {
    /// Signs every header already on the request, plus the ones it adds.
    /// The path must not need percent-encoding, and there must be no query.
    static func sign(_ request: inout URLRequest, accessKeyID: String, secret: String, region: String, date: Date) {
        guard let url = request.url, let host = url.host() else { return }
        let time = timestamp(date) // 20130524T000000Z
        let day = String(time.prefix(8))
        let emptyBody = hex(SHA256.hash(data: Data()))
        request.setValue(time, forHTTPHeaderField: "x-amz-date")
        request.setValue(emptyBody, forHTTPHeaderField: "x-amz-content-sha256")

        // URLSession sets Host itself, so it's signed but not added to the request.
        var headers = ["host": host]
        for (name, value) in request.allHTTPHeaderFields ?? [:] { headers[name.lowercased()] = value }
        let names = headers.keys.sorted()
        let signedHeaders = names.joined(separator: ";")

        let canonicalRequest = (
            ["GET", url.path(), ""] + names.map { "\($0):\(headers[$0]!)" } + ["", signedHeaders, emptyBody]
        ).joined(separator: "\n")

        let scope = "\(day)/\(region)/s3/aws4_request"
        let toSign = "AWS4-HMAC-SHA256\n\(time)\n\(scope)\n" + hex(SHA256.hash(data: Data(canonicalRequest.utf8)))

        var key = SymmetricKey(data: Data("AWS4\(secret)".utf8))
        for part in [day, region, "s3", "aws4_request"] {
            key = SymmetricKey(data: Data(HMAC<SHA256>.authenticationCode(for: Data(part.utf8), using: key)))
        }
        let signature = hex(HMAC<SHA256>.authenticationCode(for: Data(toSign.utf8), using: key))
        request.setValue(
            "AWS4-HMAC-SHA256 Credential=\(accessKeyID)/\(scope),SignedHeaders=\(signedHeaders),Signature=\(signature)",
            forHTTPHeaderField: "Authorization"
        )
    }

    private static func timestamp(_ date: Date) -> String {
        date.formatted(.iso8601.dateSeparator(.omitted).timeSeparator(.omitted))
    }

    private static func hex(_ bytes: some Sequence<UInt8>) -> String {
        bytes.map { String(format: "%02x", $0) }.joined()
    }
}
