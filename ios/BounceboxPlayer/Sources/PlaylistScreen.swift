import SwiftUI

/// The one screen of v1: "Latest bounces", with the player docked at the bottom.
/// Sizes come from the mockup, drawn for the iPhone 16 Pro Max (440 × 956 pt).
struct PlaylistScreen: View {
    let playlist: PlaylistModel
    let sync: SyncModel

    @State private var showingSettings = false

    var body: some View {
        VStack(spacing: 0) {
            header
            buttons
            VStack(spacing: 0) {
                Theme.outline.frame(height: 1)
                trackList
                PlayerCard(playlist: playlist)
                    .padding(.horizontal, 12)
            }
            .background(Theme.listTint.ignoresSafeArea(edges: .bottom))
        }
        .background(alignment: .top) {
            Image(.background)
                .resizable()
                .scaledToFill()
                .ignoresSafeArea()
                .accessibilityHidden(true)
        }
        .background(Theme.page.ignoresSafeArea())
        .foregroundStyle(Theme.text)
        .preferredColorScheme(.dark)
        .sheet(isPresented: $showingSettings) { SettingsScreen(sync: sync) }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 22) {
            Text("BOUNCEBOX")
                .font(.system(size: 15, weight: .heavy, design: .rounded))
                .tracking(2)
                .foregroundStyle(Theme.muted)
                .halo()
                .frame(height: 22)

            HStack(alignment: .bottom, spacing: 16) {
                Image(.ramenCat)
                    .frame(width: 106, height: 106)
                    .background(Theme.panel)
                    .clipShape(.rect(cornerRadius: 10))
                    .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.outline) }
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 6) {
                    Text("PLAYLIST")
                        .font(.system(size: 11, weight: .bold))
                        .tracking(1.5)
                        .foregroundStyle(Theme.muted)
                    Text("Latest bounces")
                        .font(.system(size: 30, weight: .heavy, design: .rounded))
                        .lineLimit(1)
                        .minimumScaleFactor(0.7)
                        .padding(.vertical, -1.5) // the mockup's line height, 33 pt
                        .accessibilityAddTraits(.isHeader)
                    HStack(spacing: 5) {
                        if sync.status == .synced {
                            Image(.iconCheck).accessibilityHidden(true)
                        }
                        Text(statusLine)
                            .lineLimit(2)
                            .accessibilityIdentifier("sync-status")
                    }
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(Theme.fuchsia)
                }
                .halo()

                Spacer(minLength: 0)
                Button { showingSettings = true } label: {
                    Image(systemName: "gearshape.fill")
                        .font(.system(size: 17))
                        .foregroundStyle(Theme.muted)
                        .halo()
                        .frame(width: 44, height: 44)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Settings")
                .padding(.trailing, -12) // lines the gear itself up with the right margin
                .padding(.bottom, -12)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 20)
        .padding(.top, 4)
    }

    private var statusLine: String {
        switch sync.status {
        case .starting: " "
        case .notConnected: "Not connected"
        case .checking: "Syncing…"
        case .downloading(let song, let count): count == 1 ? "Downloading…" : "Downloading \(song) of \(count)…"
        case .synced:
            (["Synced"]
                + (playlist.newCount > 0 ? ["\(playlist.newCount) new"] : [])
                + (sync.problems.isEmpty ? [] : ["\(sync.problems.count) skipped"])).joined(separator: " · ")
        case .waitingForWiFi: "Waiting for Wi-Fi"
        case .offline: "Offline"
        case .failed(let reason): reason
        }
    }

    private var buttons: some View {
        HStack(spacing: 12) {
            Button { playlist.playFromTop() } label: {
                HStack(spacing: 8) {
                    Image(.iconPlaySmall)
                    Text("Play").fontWeight(.bold)
                }
                .frame(maxWidth: .infinity, minHeight: 48)
                .foregroundStyle(Theme.page)
                .background(Theme.lilac, in: .capsule)
            }
            .accessibilityLabel("Play from the top")

            Button { playlist.shuffle() } label: {
                HStack(spacing: 8) {
                    Image(.iconShuffle)
                    Text("Shuffle").fontWeight(.semibold)
                }
                .frame(maxWidth: .infinity, minHeight: 48)
                .foregroundStyle(Theme.lilac)
                .background(Theme.panel, in: .capsule)
                .overlay { Capsule().strokeBorder(Theme.shuffleBorder, lineWidth: 2) }
            }
            .accessibilityLabel("Shuffle")
        }
        .font(.system(size: 16))
        .buttonStyle(.plain)
        .disabled(playlist.tracks.isEmpty)
        .padding(EdgeInsets(top: 18, leading: 20, bottom: 14, trailing: 20))
    }

    /// A `List`, because it brings long-press-and-drag reordering with it.
    private var trackList: some View {
        List {
            ForEach(Array(playlist.tracks.enumerated()), id: \.element.id) { index, track in
                Button { playlist.pick(track) } label: {
                    TrackRow(
                        number: index + 1,
                        track: track,
                        isCurrent: track.id == playlist.current?.id,
                        isNew: playlist.isNew(track),
                        isOnMac: playlist.isOnMac(track)
                    )
                }
                .buttonStyle(.plain)
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12))
                .listRowSeparator(.hidden)
                .listRowBackground(Color.clear)
            }
            .onMove { playlist.move(from: $0, to: $1) }
        }
        .listStyle(.plain)
        .environment(\.defaultMinListRowHeight, 0)
        .contentMargins(.vertical, 4, for: .scrollContent)
        .scrollContentBackground(.hidden)
        .scrollIndicators(.hidden)
        .refreshable { await sync.sync() }
        .overlay { if playlist.tracks.isEmpty { emptyList } }
    }

    @ViewBuilder
    private var emptyList: some View {
        switch sync.status {
        case .notConnected:
            VStack(spacing: 14) {
                Text("Connect to your bucket and your bounces show up here.")
                    .multilineTextAlignment(.center)
                    .foregroundStyle(Theme.muted)
                Button { showingSettings = true } label: {
                    Text("Connect")
                        .fontWeight(.bold)
                        .padding(.horizontal, 26)
                        .frame(minHeight: 44)
                        .foregroundStyle(Theme.page)
                        .background(Theme.lilac, in: .capsule)
                }
                .buttonStyle(.plain)
            }
            .font(.system(size: 15))
            .padding(40)
        case .synced:
            Text("No bounces yet")
                .font(.system(size: 15))
                .foregroundStyle(Theme.muted)
                .allowsHitTesting(false)
        default:
            EmptyView()
        }
    }
}
