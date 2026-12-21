import SwiftUI

@main
struct BounceboxPlayerApp: App {
    @State private var playlist: PlaylistModel
    @State private var sync: SyncModel
    /// True until the app first comes on screen, and while it's in the background.
    @State private var isAway = true
    @Environment(\.scenePhase) private var scenePhase

    init() {
        AudioSession.configure()
        let (playlist, sync) = Self.makeModels()
        _playlist = State(initialValue: playlist)
        _sync = State(initialValue: sync)
    }

    private static func makeModels() -> (PlaylistModel, SyncModel) {
        #if DEBUG
        if Sample.isRequested { return Sample.app() }
        #endif
        let library = Library(shared: .documentsDirectory)
        let playlist = PlaylistModel { library.url(for: $0) }
        return (playlist, SyncModel(library: library, playlist: playlist, store: Keychain()))
    }

    var body: some Scene {
        WindowGroup {
            PlaylistScreen(playlist: playlist, sync: sync)
                // Leaving the app or locking the phone changes `isAway`, which cancels this.
                .task(id: isAway) { if !isAway { await sync.checkWhileOpen() } }
                // A tap on the Mac's notification. Opening the app already syncs; this is for when it
                // never left the screen. Any app can open this link, so what it says is ignored.
                .onOpenURL { _ in Task { await sync.check() } }
        }
        .onChange(of: scenePhase, initial: true) { _, phase in
            // Not on every .active: Control Center and call banners pass through .inactive.
            if phase == .background {
                isAway = true
                sync.closed()
            } else if isAway {
                isAway = false
                sync.opened()
                Task { await sync.sync() }
            }
        }
    }
}
