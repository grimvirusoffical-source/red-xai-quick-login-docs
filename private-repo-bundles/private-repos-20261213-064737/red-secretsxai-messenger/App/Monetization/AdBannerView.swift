import SwiftUI
import UIKit

/// Small banner for the home list (never in a chat compose area, never in the iMessage extension).
/// Hidden for Red Secrets Plus subscribers. Rotates every 30 seconds while on screen.
struct AdBannerView: View {
    var onRemoveAds: () -> Void
    @ObservedObject private var store = PlusStore.shared
    @ObservedObject private var feed = AdFeed.shared
    @Environment(\.openURL) private var openURL
    @State private var ad: AdItem?
    private let timer = Timer.publish(every: 30, on: .main, in: .common).autoconnect()

    var body: some View {
        if !store.isPlus {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(ad?.isHouse == false ? "Sponsored" : "From Red-XAI")
                    Spacer()
                    Button("Remove ads", action: onRemoveAds)
                        .accessibilityIdentifier("ads.remove")
                }
                .font(.caption2).foregroundStyle(.secondary).buttonStyle(.borderless)

                if let ad {
                    Button {
                        if let u = ad.linkURL { openURL(u) }   // Safari; nothing is reported anywhere
                    } label: {
                        AdArt(ad: ad)
                            .aspectRatio(6, contentMode: .fit)
                            .frame(maxWidth: .infinity)
                            .clipShape(RoundedRectangle(cornerRadius: 10))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(ad.title). \(ad.subtitle ?? ""). Opens in Safari.")
                }
                Link("Advertise here from $50/month", destination: AdConfig.advertiseURL)
                    .font(.caption2)
            }
            .task { await feed.refresh(); if ad == nil { ad = feed.pick() } }
            .onAppear { if ad == nil { ad = feed.pick() } }
            .onReceive(timer) { _ in ad = feed.pick(avoiding: ad) }
            .onReceive(feed.$payload) { _ in ad = feed.pick() }
        }
    }
}

private struct AdArt: View {
    let ad: AdItem
    var body: some View {
        if UIImage(named: ad.id) != nil {          // bundled house art: no network needed
            Image(ad.id).resizable().scaledToFill()
        } else if let u = ad.imageURL {
            AsyncImage(url: u) { phase in
                if let img = phase.image { img.resizable().scaledToFill() } else { TextArt(ad: ad) }
            }
        } else {
            TextArt(ad: ad)
        }
    }
}

private struct TextArt: View {
    let ad: AdItem
    var body: some View {
        ZStack(alignment: .leading) {
            LinearGradient(colors: [Color(white: 0.12), Color(white: 0.05)], startPoint: .leading, endPoint: .trailing)
            VStack(alignment: .leading, spacing: 2) {
                Text(ad.title).font(.subheadline.bold()).foregroundStyle(.white)
                if let s = ad.subtitle { Text(s).font(.caption).foregroundStyle(.white.opacity(0.7)).lineLimit(1) }
            }
            .padding(.horizontal, 14)
        }
    }
}
