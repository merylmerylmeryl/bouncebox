import SwiftUI

@main
struct BounceboxPlayerApp: App {
    @State private var model: PlayerModel

    init() {
        AudioSession.configure()
        _model = State(initialValue: PlayerModel(url: Bundle.main.url(forResource: "test", withExtension: "m4a")))
    }

    var body: some Scene {
        WindowGroup {
            PlayerView(model: model)
        }
    }
}
