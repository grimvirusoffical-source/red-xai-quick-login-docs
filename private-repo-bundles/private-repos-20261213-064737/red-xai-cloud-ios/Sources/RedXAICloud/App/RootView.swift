import SwiftUI

struct RootView: View {
    @Environment(AppState.self) private var app

    var body: some View {
        ZStack {
            switch app.phase {
            case .signedOut:
                SignInView()
            case .twoFactor:
                NavigationStack { TwoFactorView() }
            case .main:
                MainTabs()
            }
            if app.covered && app.phase == .main && app.lockEnabled && !app.isLocked {
                Theme.background.ignoresSafeArea()
                    .overlay(Image("BrandMark").resizable().scaledToFit().frame(width: 64, height: 64)
                        .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
            }
            if app.isLocked && app.phase == .main {
                LockView().transition(.opacity)
            }
        }
        .animation(.easeInOut(duration: 0.2), value: app.isLocked)
        .animation(.easeInOut(duration: 0.2), value: app.phase)
        .screenBackground()
    }
}

struct MainTabs: View {
    var body: some View {
        TabView {
            NavigationStack { DashboardView() }
                .tabItem { Label("Home", systemImage: "house") }
            NavigationStack { SitesView() }
                .tabItem { Label("Sites", systemImage: "globe") }
            NavigationStack { DatabasesView() }
                .tabItem { Label("Data", systemImage: "cylinder.split.1x2") }
            NavigationStack { ComputeView() }
                .tabItem { Label("Compute", systemImage: "cpu") }
            NavigationStack { MoreView() }
                .tabItem { Label("More", systemImage: "ellipsis") }
        }
        .toolbarBackground(Theme.card, for: .tabBar)
    }
}
