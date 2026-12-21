enum TimeFormat {
    /// `m:ss`, e.g. 0:00, 0:59, 1:05, 61:01. Rounds down, like a running clock.
    /// NaN, infinite or negative values show as 0:00.
    static func clock(_ seconds: Double) -> String {
        guard seconds.isFinite, seconds > 0 else { return "0:00" }
        let total = Int(seconds.rounded(.down))
        let secs = total % 60
        return "\(total / 60):" + (secs < 10 ? "0" : "") + "\(secs)"
    }
}
