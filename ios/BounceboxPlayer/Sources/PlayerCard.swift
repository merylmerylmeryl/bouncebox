import SwiftUI

/// The docked player: what's playing, the scrubber, and −5 · previous · play/pause · next · +5.
struct PlayerCard: View {
    let playlist: PlaylistModel

    private var player: PlayerModel { playlist.player }

    var body: some View {
        VStack(spacing: 0) {
            nowPlaying
            ScrubBar(player: player)
                .padding(.top, 12)
            HStack {
                Text(TimeFormat.clock(player.displayTime))
                Spacer()
                Text(TimeFormat.clock(player.duration ?? 0))
            }
            .font(.system(size: 12, weight: .medium).monospacedDigit())
            .foregroundStyle(Theme.muted)
            .padding(.top, 6)
            .accessibilityHidden(true) // the scrubber says it
            controls
                .padding(.top, 8)
        }
        .padding(22)
        .background(Theme.card, in: .rect(cornerRadius: 10))
        .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.cardBorder, lineWidth: 2) }
    }

    private var nowPlaying: some View {
        HStack(spacing: 12) {
            Image(.musicNote)
                .frame(width: 50, height: 50)
                .background(Theme.page, in: .rect(cornerRadius: 10))
                .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.outline) }
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 3) {
                Text(playlist.current?.title ?? "Nothing here yet")
                    .font(.system(size: 16, weight: .bold))
                    .foregroundStyle(Theme.fuchsia)
                    .lineLimit(1)
                if let problem = player.problem {
                    Text(problem)
                        .font(.system(size: 12))
                        .lineLimit(2)
                } else if let track = playlist.current, let version = track.newest {
                    Text("\(track.subtitle) · v\(version.version)")
                        .font(.system(size: 13))
                        .foregroundStyle(Theme.muted)
                        .lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("now-playing")
        }
    }

    private var controls: some View {
        HStack(spacing: 0) {
            skipButton(.iconBack, by: -Skip.interval)
                .accessibilityLabel("Back 5 seconds")
            Spacer(minLength: 0)
            Button { playlist.previous() } label: {
                Image(.iconPrevious).frame(width: 52, height: 52).contentShape(.rect)
            }
            .accessibilityLabel("Previous track")
            Spacer(minLength: 0)
            Button { player.togglePlayPause() } label: {
                Image(player.isPlaying ? .iconPause : .iconPlay)
                    .foregroundStyle(Theme.page)
                    .frame(width: 58, height: 58)
                    .background(Theme.lilac, in: .circle)
            }
            .disabled(player.problem != nil || playlist.current == nil)
            .accessibilityLabel(player.isPlaying ? "Pause" : "Play")
            Spacer(minLength: 0)
            Button { playlist.next() } label: {
                Image(.iconNext).frame(width: 52, height: 52).contentShape(.rect)
            }
            .accessibilityLabel("Next track")
            Spacer(minLength: 0)
            skipButton(.iconForward, by: Skip.interval)
                .accessibilityLabel("Forward 5 seconds")
        }
        .foregroundStyle(Theme.lilac)
        .buttonStyle(.plain)
        .padding(.horizontal, 2)
    }

    private func skipButton(_ icon: ImageResource, by delta: Double) -> some View {
        Button { player.skip(by: delta) } label: {
            Image(icon)
                .overlay {
                    Text("\(Int(Skip.interval))")
                        .font(.system(size: 12.75, weight: .bold))
                        .offset(y: 1.7)
                }
                .foregroundStyle(Theme.text)
                .frame(width: 52, height: 52)
                .contentShape(.rect)
        }
        .disabled(player.problem != nil || player.duration == nil)
    }
}
