import Foundation

/// Where the songs are, and the phone's read-only key to them. Kept in the Keychain.
struct BucketSettings: Codable, Equatable {
    var bucket: String
    var region: String
    var accessKeyID: String
    var secret: String

    /// Trims pasted whitespace and checks each part, so a typo can't point the app (and its
    /// signed requests) at any host other than an S3 bucket.
    init(bucket: String, region: String, accessKeyID: String, secret: String) throws {
        func clean(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
        self.bucket = clean(bucket)
        self.region = clean(region)
        // Password managers and notes can add line breaks or invisible characters anywhere.
        func compact(_ text: String) -> String {
            String(String.UnicodeScalarView(text.unicodeScalars.filter {
                !$0.properties.isWhitespace && $0.properties.generalCategory != .format && $0.properties.generalCategory != .control
            }))
        }
        self.accessKeyID = compact(accessKeyID)
        self.secret = compact(secret)

        // No dots: S3's certificate doesn't cover bucket names that have them.
        guard self.bucket.wholeMatch(of: /[a-z0-9][a-z0-9-]{1,61}[a-z0-9]/) != nil else { throw Invalid.bucket }
        guard self.region.wholeMatch(of: /[a-z]{2}(-[a-z]+)+-[0-9]/) != nil else { throw Invalid.region }
        guard self.accessKeyID.wholeMatch(of: /[A-Z0-9]{16,128}/) != nil else { throw Invalid.accessKeyID }
        guard self.secret.wholeMatch(of: /[A-Z0-9]{20}/) == nil else { throw Invalid.secretIsAKeyID }
        guard self.secret.wholeMatch(of: /[A-Za-z0-9\/+=]{16,}/) != nil else {
            throw Invalid.secret(length: self.secret.count)
        }
    }

    var host: String { "\(bucket).s3.\(region).amazonaws.com" }

    enum Invalid: LocalizedError, Equatable {
        case bucket, region, accessKeyID, secretIsAKeyID
        case secret(length: Int)

        var errorDescription: String? {
            switch self {
            case .bucket: "The bucket name can only have lowercase letters, digits and dashes."
            case .region: "The region should look like us-east-1."
            case .accessKeyID: "The access key ID should be capital letters and digits, like AKIA…"
            case .secretIsAKeyID: "That's an access key ID. The secret is the longer one, 40 characters."
            case .secret(0): "The secret access key is missing."
            case .secret(let length):
                "That's not a secret access key. You pasted \(length) characters; AWS's have 40, only letters, digits, / and +. Copy just the secret, without its label."
            }
        }
    }
}
