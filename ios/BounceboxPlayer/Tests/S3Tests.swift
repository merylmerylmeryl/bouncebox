import Foundation
import Testing
@testable import BounceboxPlayer

struct S3Tests {
    /// The "GET Object" example from AWS's own documentation, with its published signature:
    /// https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
    @Test func signatureMatchesAWSsExample() throws {
        var request = URLRequest(url: URL(string: "https://examplebucket.s3.amazonaws.com/test.txt")!)
        request.setValue("bytes=0-9", forHTTPHeaderField: "Range")
        S3Signer.sign(
            &request, accessKeyID: "AKIAIOSFODNN7EXAMPLE", secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
            region: "us-east-1", date: try Date("2013-05-24T00:00:00Z", strategy: .iso8601)
        )
        #expect(request.value(forHTTPHeaderField: "x-amz-date") == "20130524T000000Z")
        #expect(request.value(forHTTPHeaderField: "Authorization") == """
            AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request,\
            SignedHeaders=host;range;x-amz-content-sha256;x-amz-date,\
            Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41
            """)
    }

    @Test(arguments: [
        "songs/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.m4a", "songs/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.mp3",
    ])
    func acceptsTheMacsKeys(key: String) throws {
        let parsed = try #require(SongKey(key))
        #expect(parsed.fileName == key.dropFirst(6))
        #expect(parsed.contentType == (key.hasSuffix("mp3") ? "audio/mpeg" : "audio/mp4"))
    }

    @Test(arguments: [
        "", "catalog.json", "songs/", "songs/x.m4a", "songs/../catalog.json",
        "songs/../../9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.m4a",
        "other/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.m4a", "songs/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.exe",
        "songs/9B7E2D9B7E2D9B7E2D9B7E2D9B7E2D9B.m4a", "songs/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.m4a?x=1",
        "songs/9b7e2d9b7e2d9b7e2d9b7e2d9b7e2d9b.m4a\n",
    ])
    func refusesAnyOtherKey(key: String) {
        #expect(SongKey(key) == nil)
    }

    private func settings(
        bucket: String = "bouncebox-songs-ab12", region: String = "us-east-1",
        id: String = "AKIAIOSFODNN7EXAMPLE", secret: String = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
    ) throws -> BucketSettings {
        try BucketSettings(bucket: bucket, region: region, accessKeyID: id, secret: secret)
    }

    @Test func settingsTrimPastedWhitespace() throws {
        let settings = try settings(bucket: " bouncebox-songs-ab12\n", region: "eu-west-2 ")
        #expect(settings.host == "bouncebox-songs-ab12.s3.eu-west-2.amazonaws.com")
    }

    /// Nothing typed in settings can send the signed requests to another host.
    @Test(arguments: ["", "evil.com/", "evil.com/a", "a.b", "user@evil", "UPPER", "-ab", "evil.com#", "a b c"])
    func settingsRefuseABadBucket(bucket: String) {
        #expect(throws: BucketSettings.Invalid.bucket) { try settings(bucket: bucket) }
    }

    @Test func settingsRefuseOtherTypos() {
        #expect(throws: BucketSettings.Invalid.region) { try settings(region: "evil.com/us-east-1") }
        #expect(throws: BucketSettings.Invalid.region) { try settings(region: "US East") }
        #expect(throws: BucketSettings.Invalid.accessKeyID) { try settings(id: "akia") }
        #expect(throws: BucketSettings.Invalid.secret(length: 0)) { try settings(secret: " ") }
        #expect(throws: BucketSettings.Invalid.secret(length: 27)) { try settings(secret: "Secret access key: wJalrXUtnFE") }
        #expect(throws: BucketSettings.Invalid.secretIsAKeyID) { try settings(secret: "AKIAIOSFODNN7EXAMPLE") }
    }

    @Test func secretIgnoresLineBreaksAndInvisibleCharacters() throws {
        let pasted = "\u{FEFF}wJalrXUtnFEMI/K7MDENG\n/bPxRfi\u{200B}CYEXAMPLEKEY\u{A0}\r\n"
        #expect(try settings(secret: pasted) == settings())
    }

    @MainActor
    @Test func keychainRoundTrip() throws {
        let keychain = Keychain(account: "test-\(UUID().uuidString)")
        defer { keychain.delete() }
        #expect(keychain.load() == nil)
        try keychain.save(settings())
        #expect(try keychain.load() == settings())
        try keychain.save(settings(region: "eu-west-2")) // replaces
        #expect(keychain.load()?.region == "eu-west-2")
        keychain.delete()
        #expect(keychain.load() == nil)
    }
}
