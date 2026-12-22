import AVFoundation
import SwiftUI

@main
struct PlayloftApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @AppStorage("host") private var host = ""

    init() {
        // Keeps audio going with the screen locked or the silent switch on.
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
    }

    var body: some Scene {
        WindowGroup {
            if let url = URL(string: host), !host.isEmpty {
                PlayerScreen(url: url, changeHost: { host = "" })
            } else {
                ConnectScreen(connect: { host = $0.absoluteString })
            }
        }
    }
}

final class AppDelegate: NSObject, UIApplicationDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        _ = SavedStore.shared // picks up downloads that went on while the app was closed
        return true
    }

    func application(_ application: UIApplication, handleEventsForBackgroundURLSession identifier: String,
                     completionHandler: @escaping () -> Void) {
        SavedStore.shared.finishedInBackground = completionHandler
    }
}

extension Color {
    static let ground = Color(red: 0.051, green: 0.169, blue: 0.141)
    static let raised = Color(red: 0.086, green: 0.227, blue: 0.192)
    static let signal = Color(red: 1, green: 0.627, blue: 0.498)
}
