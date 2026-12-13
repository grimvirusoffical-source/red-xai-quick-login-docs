import SwiftUI

@main
struct RedXAICloudApp: App {
    @State private var app = AppState()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(app)
                .preferredColorScheme(.dark)
                .tint(Theme.red)
                .onChange(of: scenePhase) { _, phase in
                    app.scenePhaseChanged(phase)
                }
        }
    }
}
