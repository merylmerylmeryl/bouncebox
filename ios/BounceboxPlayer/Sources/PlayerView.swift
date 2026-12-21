import SwiftUI

/// P1's bare screen: title, scrubber, elapsed / total, and −5 · play/pause · +5.
/// No styling yet; that's P2.
struct PlayerView: View {
    let model: PlayerModel

    var body: some View {
        VStack(spacing: 24) {
            VStack(spacing: 4) {
                Text(model.title).font(.title2).bold()
                if !model.artist.isEmpty {
                    Text(model.artist).foregroundStyle(.secondary)
                }
            }

            if let problem = model.problem {
                Text(problem).foregroundStyle(.red).multilineTextAlignment(.center)
            }

            Slider(
                value: Binding(get: { model.displayTime }, set: { model.scrubTime = $0 }),
                in: 0...(model.duration ?? 1),
                onEditingChanged: { editing in
                    editing ? model.beginScrubbing() : model.endScrubbing()
                }
            )
            .disabled(model.duration == nil)
            .accessibilityLabel("Position")

            Text("\(TimeFormat.clock(model.displayTime)) / \(TimeFormat.clock(model.duration ?? 0))")
                .monospacedDigit()
                .foregroundStyle(.secondary)

            HStack(spacing: 48) {
                Button { model.skip(by: -Skip.interval) } label: {
                    Image(systemName: "gobackward.5")
                }
                .accessibilityLabel("Back 5 seconds")

                Button { model.togglePlayPause() } label: {
                    Image(systemName: model.isPlaying ? "pause.fill" : "play.fill")
                        .frame(width: 44)
                }
                .accessibilityLabel(model.isPlaying ? "Pause" : "Play")

                Button { model.skip(by: Skip.interval) } label: {
                    Image(systemName: "goforward.5")
                }
                .accessibilityLabel("Forward 5 seconds")
            }
            .font(.largeTitle)
            .disabled(model.problem != nil || model.duration == nil)
        }
        .padding(32)
    }
}
