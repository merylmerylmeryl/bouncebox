/// Where a skip lands. The on-screen −5/+5 buttons, the lock screen and the
/// scrubber all go through `target`, so none of them can seek out of range.
enum Skip {
    /// Seconds per skip (PLAN.md: 5, not 10).
    static let interval: Double = 5

    /// `current + delta`, never below 0 and, once the duration is known, never past the end.
    ///
    /// A duration that is nil, NaN, infinite or not positive counts as unknown (the file
    /// hasn't loaded yet), so only the 0 floor applies. A NaN or negative `current`
    /// counts as 0, and a non-finite `delta` as no move.
    static func target(from current: Double, by delta: Double, duration: Double?) -> Double {
        let start = current.isFinite ? max(current, 0) : 0
        let moved = max(start + (delta.isFinite ? delta : 0), 0)
        guard let duration, duration.isFinite, duration > 0 else { return moved }
        return min(moved, duration)
    }
}
