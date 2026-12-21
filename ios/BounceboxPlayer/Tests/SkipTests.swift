import Testing
@testable import BounceboxPlayer

struct SkipTests {
    @Test func intervalIsFiveSeconds() {
        #expect(Skip.interval == 5)
    }

    @Test func middleOfSongMovesExactlyFive() {
        #expect(Skip.target(from: 60, by: 5, duration: 180) == 65)
        #expect(Skip.target(from: 60, by: -5, duration: 180) == 55)
    }

    @Test func neverBelowZero() {
        #expect(Skip.target(from: 2, by: -5, duration: 180) == 0)
        #expect(Skip.target(from: 4.999, by: -5, duration: 180) == 0)
        #expect(Skip.target(from: 0, by: -5, duration: 180) == 0)
        #expect(Skip.target(from: 5, by: -5, duration: 180) == 0)
    }

    @Test func neverPastTheEnd() {
        #expect(Skip.target(from: 178, by: 5, duration: 180) == 180)
        #expect(Skip.target(from: 180, by: 5, duration: 180) == 180)
        #expect(Skip.target(from: 175, by: 5, duration: 180) == 180)
    }

    @Test(arguments: [Double?.none, Double.nan, Double.infinity, 0, -1])
    func unknownDurationOnlyFloorsAtZero(duration: Double?) {
        #expect(Skip.target(from: 60, by: 5, duration: duration) == 65)
        #expect(Skip.target(from: 2, by: -5, duration: duration) == 0)
    }

    @Test func badStartingTimeCountsAsZero() {
        #expect(Skip.target(from: .nan, by: 5, duration: 180) == 5)
        #expect(Skip.target(from: .nan, by: -5, duration: 180) == 0)
        #expect(Skip.target(from: -3, by: 5, duration: 180) == 5)
    }

    @Test func badDeltaDoesNotMove() {
        #expect(Skip.target(from: 60, by: .nan, duration: 180) == 60)
        #expect(Skip.target(from: 60, by: .infinity, duration: 180) == 60)
    }

    @Test func songShorterThanFiveSeconds() {
        #expect(Skip.target(from: 1, by: 5, duration: 3) == 3)
        #expect(Skip.target(from: 1, by: -5, duration: 3) == 0)
    }

    /// `seek(to:)` clamps with `by: 0`, e.g. a lock-screen drag past the end.
    @Test func clampingAPositionWithoutMoving() {
        #expect(Skip.target(from: 200, by: 0, duration: 180) == 180)
        #expect(Skip.target(from: -1, by: 0, duration: 180) == 0)
        #expect(Skip.target(from: 42.5, by: 0, duration: 180) == 42.5)
    }
}
