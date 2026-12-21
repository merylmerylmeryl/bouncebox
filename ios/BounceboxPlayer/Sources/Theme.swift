import SwiftUI

/// Colors from the "Look" section of docs/PLAN.md.
enum Theme {
    static let page = Color(hex: 0x0E0B24)
    static let panel = Color(hex: 0x1A1442)
    static let text = Color(hex: 0xF1ECFF)
    static let muted = Color(hex: 0xB7A9FF)
    static let outline = Color(hex: 0x7A5CFF)
    static let fuchsia = Color(hex: 0xFF4FD8)
    static let newBadge = Color(hex: 0xF6B6DD)
    /// Play and play/pause buttons.
    static let lilac = Color(hex: 0xE4DDFF)
    static let shuffleBorder = Color(hex: 0x5630FF)
    static let listTint = page.opacity(0.86)
    static let playingRow = outline.opacity(0.22)
    static let card = Color(hex: 0x030011)
    static let cardBorder = Color(hex: 0x471DFF)
    static let scrubTrack = Color(hex: 0x3A3180)
}

extension Color {
    init(hex: UInt32) {
        self.init(
            red: Double(hex >> 16 & 0xFF) / 255,
            green: Double(hex >> 8 & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255
        )
    }
}

extension View {
    /// Dark halo that keeps the header readable over the city lights.
    func halo() -> some View {
        shadow(color: Theme.page, radius: 1.5)
            .shadow(color: Theme.page, radius: 4)
            .shadow(color: Theme.page, radius: 7)
    }
}
