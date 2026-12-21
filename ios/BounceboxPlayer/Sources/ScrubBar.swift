import SwiftUI

/// The 4 pt fuchsia scrubber. The player seeks once, when the finger lifts.
struct ScrubBar: View {
    let player: PlayerModel

    @State private var isDragging = false
    /// Finger minus thumb center when the drag began, so grabbing the thumb off-center
    /// doesn't move it.
    @State private var grabOffset: CGFloat = 0
    /// Resets by itself even if iOS cancels the drag, which `onEnded` doesn't report.
    @GestureState private var fingerDown = false

    private static let thumb: CGFloat = 14

    var body: some View {
        GeometryReader { geometry in
            let width = geometry.size.width
            ZStack(alignment: .leading) {
                Capsule().fill(Theme.scrubTrack).frame(height: 4)
                Capsule().fill(Theme.fuchsia).frame(width: width * fraction, height: 4)
                Circle()
                    .fill(Theme.fuchsia)
                    .frame(width: Self.thumb, height: Self.thumb)
                    // Keeps the thumb inside the bar at both ends.
                    .offset(x: (width - Self.thumb) * fraction)
            }
            .frame(height: 4)
            .contentShape(.rect.inset(by: -14)) // a 32 pt tall touch target
            .gesture(drag(width: width))
        }
        .frame(height: 4)
        .onChange(of: fingerDown) { _, down in
            guard !down, isDragging else { return }
            isDragging = false
            player.endScrubbing()
        }
        .accessibilityRepresentation {
            Slider(
                value: Binding(get: { player.displayTime }, set: { player.seek(to: $0) }),
                in: 0...(player.duration ?? 1)
            ) { Text("Position") }
                .accessibilityValue(TimeFormat.clock(player.displayTime))
                .accessibilityIdentifier("scrubber")
        }
    }

    private var fraction: Double {
        guard let duration = player.duration, duration > 0 else { return 0 }
        return min(max(player.displayTime / duration, 0), 1)
    }

    private func drag(width: CGFloat) -> some Gesture {
        DragGesture(minimumDistance: 0)
            .updating($fingerDown) { _, down, _ in down = true }
            .onChanged { value in
                let travel = width - Self.thumb
                guard let duration = player.duration, travel > 0 else { return }
                if !isDragging {
                    isDragging = true
                    let fromThumb = value.startLocation.x - (Self.thumb / 2 + travel * fraction)
                    // A touch elsewhere on the bar brings the thumb to the finger.
                    grabOffset = abs(fromThumb) <= 22 ? fromThumb : 0
                    player.beginScrubbing()
                }
                let x = value.location.x - grabOffset - Self.thumb / 2
                player.scrubTime = min(max(x / travel, 0), 1) * duration
            }
    }
}
