import SwiftUI

/// Number · title and badges over artist and date · duration over version.
struct TrackRow: View {
    let number: Int
    let track: Track
    let isCurrent: Bool
    let isNew: Bool
    let isOnMac: Bool

    var body: some View {
        HStack(spacing: 10) {
            Text("\(number)")
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(Theme.muted)
                .frame(width: 28)

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(track.title)
                        .font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(isCurrent ? Theme.fuchsia : Theme.text)
                    if let variant = track.variant {
                        Text(variant.uppercased())
                            .badge(weight: .bold)
                            .foregroundStyle(Theme.muted)
                            .overlay { RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.outline) }
                    }
                    if isNew {
                        Text("NEW")
                            .badge(weight: .heavy)
                            .foregroundStyle(Theme.page)
                            .background(Theme.newBadge, in: .rect(cornerRadius: 6))
                    }
                }
                Text(isOnMac ? track.subtitle : "\(track.subtitle) · not on Mac")
                    .font(.system(size: 13))
                    .foregroundStyle(Theme.muted)
            }
            .lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading)

            if let version = track.newest {
                VStack(alignment: .trailing, spacing: 4) {
                    Text(TimeFormat.clock(version.duration))
                        .font(.system(size: 14, weight: .semibold).monospacedDigit())
                        .foregroundStyle(.white)
                    Text("v\(version.version)")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.muted)
                }
            }
        }
        .padding(.horizontal, 8)
        .frame(height: 59.5)
        .background(isCurrent ? Theme.playingRow : .clear, in: .rect(cornerRadius: 12))
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isCurrent ? .isSelected : [])
    }
}

private extension Text {
    /// Badges keep their size; a long title is what gets cut short.
    func badge(weight: Font.Weight) -> some View {
        font(.system(size: 10, weight: weight))
            .tracking(0.8)
            .padding(.horizontal, 6)
            .padding(.vertical, 3)
            .fixedSize()
    }
}
