import SwiftUI
import WebKit

/// Shows the host's own interface, with native playback, AirPlay and background audio.
struct PlayerScreen: View {
    let url: URL
    let changeHost: () -> Void
    @State private var failure: String?
    @State private var attempt = 0
    @State private var showingSaved = false

    var body: some View {
        ZStack {
            Color.ground.ignoresSafeArea()
            if let failure {
                VStack(alignment: .leading, spacing: 16) {
                    Text("Can’t Reach the Host").font(.title.bold())
                    Text("Check that Playloft is open on that computer and that your phone is on the same network.")
                    Text(failure).font(.footnote).foregroundStyle(.secondary)
                    Button("Try Again") {
                        self.failure = nil
                        attempt += 1
                    }
                    .buttonStyle(.borderedProminent)
                    Button("Saved on This iPhone") { showingSaved = true }
                    Button("Choose Another Host", action: changeHost)
                }
                .tint(.signal)
                .padding(24)
                .preferredColorScheme(.dark)
            } else {
                HostWebView(url: url, failed: { failure = $0 }, changeHost: changeHost, showSaved: { showingSaved = true })
                    .id(attempt)
                    .ignoresSafeArea()
            }
        }
        .sheet(isPresented: $showingSaved) { SavedScreen() }
    }
}

struct HostWebView: UIViewRepresentable {
    let url: URL
    let failed: (String) -> Void
    let changeHost: () -> Void
    let showSaved: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.allowsInlineMediaPlayback = true
        config.allowsPictureInPictureMediaPlayback = true
        config.mediaTypesRequiringUserActionForPlayback = []
        config.applicationNameForUserAgent = "PlayloftApp"
        config.userContentController.add(context.coordinator, name: "playloft")

        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.uiDelegate = context.coordinator
        view.allowsBackForwardNavigationGestures = true
        view.scrollView.contentInsetAdjustmentBehavior = .never // the page handles the notch
        view.isOpaque = false
        view.backgroundColor = .clear
        view.load(URLRequest(url: url))
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {}

    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) {
        view.configuration.userContentController.removeScriptMessageHandler(forName: "playloft")
    }

    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, WKDownloadDelegate {
        private let parent: HostWebView
        init(_ parent: HostWebView) { self.parent = parent }

        // What the page asks of the app: “Change Host”, “Saved on This iPhone” and “Save on This iPhone”.
        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.frameInfo.isMainFrame, let page = message.webView?.url, page.host == parent.url.host else { return }
            switch message.body {
            case let text as String where text == "changeHost":
                parent.changeHost()
            case let text as String where text == "downloads":
                parent.showSaved()
            case let request as [String: Any] where request["action"] as? String == "download":
                message.webView?.configuration.websiteDataStore.httpCookieStore.getAllCookies { cookies in
                    if SavedStore.shared.save(request, from: page, cookies: cookies) { self.parent.showSaved() }
                }
            default:
                break
            }
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            let code = (error as NSError).code
            // Cancelled loads, and ones that turned into a download, are not failures.
            if code != NSURLErrorCancelled && code != 102 { parent.failed(error.localizedDescription) }
        }

        // Links that open a new window lead out of the host, so they open in the browser.
        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                     for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
            if let url = action.request.url, ["http", "https"].contains(url.scheme ?? "") { UIApplication.shared.open(url) }
            return nil
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { webView.reload() }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            decisionHandler(action.shouldPerformDownload ? .download : .allow)
        }

        func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
            download.delegate = self
        }

        func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String,
                      completionHandler: @escaping (URL?) -> Void) {
            let folder = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
            let file = folder.appendingPathComponent((suggestedFilename as NSString).lastPathComponent)
            try? FileManager.default.removeItem(at: file) // WebKit refuses to replace a file
            completionHandler(file)
        }
    }
}
