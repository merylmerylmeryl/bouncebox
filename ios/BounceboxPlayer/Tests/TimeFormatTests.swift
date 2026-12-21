import Testing
@testable import BounceboxPlayer

struct TimeFormatTests {
    @Test(arguments: [
        (0.0, "0:00"),
        (0.9, "0:00"),
        (59.99, "0:59"),
        (65, "1:05"),
        (159.2, "2:39"),
        (3661, "61:01"),
    ])
    func clock(seconds: Double, expected: String) {
        #expect(TimeFormat.clock(seconds) == expected)
    }

    @Test(arguments: [Double.nan, Double.infinity, -Double.infinity, -5])
    func badValuesShowZero(seconds: Double) {
        #expect(TimeFormat.clock(seconds) == "0:00")
    }
}
