import AVKit
import SwiftUI
import WebKit

/// A video or track kept on this device.
struct SavedItem: Codable, Identifiable, Equatable {
    var id: String
    var title: String
    var subtitle: String
    var kind: String
    var file: String
    var position: Double = 0
}

struct RunningDownload: Identifiable {
    var item: SavedItem
    /// Negative when the size is unknown, as with converted videos.
    var fraction: Double
    var id: String { item.id }
}

/// Downloads in the background and remembers what is on the device.
/// Files are in Documents, so the Files app shows them too.
final class SavedStore: NSObject, ObservableObject, URLSessionDownloadDelegate {
    static let shared = SavedStore()

    @Published private(set) var items: [SavedItem] = []
    @Published private(set) var active: [String: RunningDownload] = [:]
    @Published var problem: String?
    var finishedInBackground: (() -> Void)?

    private var session: URLSession!
    private let folder = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
    private var index: URL {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("saved.json")
    }

    override private init() {
        super.init()
        if let data = try? Data(contentsOf: index), let saved = try? JSONDecoder().decode([SavedItem].self, from: data) {
            items = saved.filter { FileManager.default.fileExists(atPath: url(for: $0).path) }
        }
        let config = URLSessionConfiguration.background(withIdentifier: "app.playloft.player.saved")
        config.httpShouldSetCookies = false
        config.httpCookieStorage = nil
        config.timeoutIntervalForRequest = 600 // converting may take a while to begin
        config.isDiscretionary = false
        config.sessionSendsLaunchEvents = true
        session = URLSession(configuration: config, delegate: self, delegateQueue: .main)
        session.getAllTasks { tasks in
            DispatchQueue.main.async {
                for task in tasks {
                    if let item = Self.item(of: task), self.active[item.id] == nil { self.active[item.id] = RunningDownload(item: item, fraction: -1) }
                }
            }
        }
    }

    func url(for item: SavedItem) -> URL { folder.appendingPathComponent(item.file) }

    /// Starts a download the page asked for. Returns false when the request makes no sense.
    func save(_ request: [String: Any], from page: URL, cookies: [HTTPCookie]) -> Bool {
        guard let id = request["id"] as? String, let title = request["title"] as? String,
              let path = request["url"] as? String, let url = URL(string: path, relativeTo: page)?.absoluteURL,
              // The sign-in cookie must only ever go to the host itself.
              url.host == page.host, url.port == page.port, url.scheme == page.scheme else { return false }
        if active[id] != nil || items.contains(where: { $0.id == id }) { return true }

        let ext = (request["ext"] as? String ?? "").filter { $0.isLetter || $0.isNumber }.lowercased()
        let item = SavedItem(id: id, title: title, subtitle: request["subtitle"] as? String ?? "",
                             kind: request["kind"] as? String ?? "video",
                             file: freeName(title, ext.isEmpty ? "mp4" : ext))
        var load = URLRequest(url: url)
        let mine = cookies.filter { $0.domain.trimmingCharacters(in: CharacterSet(charactersIn: ".")) == page.host }
        for (name, value) in HTTPCookie.requestHeaderFields(with: mine) { load.setValue(value, forHTTPHeaderField: name) }

        let task = session.downloadTask(with: load)
        // The description outlives the app, so a download that ends later still knows what it is.
        task.taskDescription = (try? JSONEncoder().encode(item)).flatMap { String(data: $0, encoding: .utf8) }
        active[id] = RunningDownload(item: item, fraction: 0)
        problem = nil
        task.resume()
        return true
    }

    func cancel(_ item: SavedItem) {
        active[item.id] = nil
        session.getAllTasks { tasks in
            tasks.filter { Self.item(of: $0)?.id == item.id }.forEach { $0.cancel() }
        }
    }

    func remove(_ item: SavedItem) {
        try? FileManager.default.removeItem(at: url(for: item))
        items.removeAll { $0.id == item.id }
        write()
    }

    func remember(_ position: Double, for item: SavedItem) {
        guard position.isFinite, let i = items.firstIndex(where: { $0.id == item.id }) else { return }
        items[i].position = position
        write()
    }

    private func write() {
        try? FileManager.default.createDirectory(at: index.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? JSONEncoder().encode(items).write(to: index, options: .atomic)
    }

    private func freeName(_ title: String, _ ext: String) -> String {
        let bad = CharacterSet(charactersIn: "/\\:?%*|\"<>").union(.controlCharacters)
        var base = String(title.components(separatedBy: bad).joined(separator: " ").prefix(80)).trimmingCharacters(in: .whitespaces)
        if base.isEmpty || base.hasPrefix(".") { base = "Saved" }
        let taken = Set(items.map { $0.file } + active.values.map { $0.item.file })
        var name = "\(base).\(ext)"
        var n = 2
        while taken.contains(name) || FileManager.default.fileExists(atPath: folder.appendingPathComponent(name).path) {
            name = "\(base) \(n).\(ext)"
            n += 1
        }
        return name
    }

    private static func item(of task: URLSessionTask) -> SavedItem? {
        task.taskDescription.flatMap { try? JSONDecoder().decode(SavedItem.self, from: Data($0.utf8)) }
    }

    // MARK: URLSessionDownloadDelegate, called on the main queue

    func urlSession(_ session: URLSession, downloadTask: URLSessionDownloadTask, didWriteData bytes: Int64,
                    totalBytesWritten written: Int64, totalBytesExpectedToWrite total: Int64) {
        guard let item = Self.item(of: downloadTask), active[item.id] != nil else { return }
        active[item.id] = RunningDownload(item: item, fraction: total > 0 ? Double(written) / Double(total) : -1)
    }

    func urlSession(_ session: URLSession, downloadTask: URLSessionDownloadTask, didFinishDownloadingTo location: URL) {
        guard let item = Self.item(of: downloadTask) else { return }
        guard (downloadTask.response as? HTTPURLResponse)?.statusCode == 200 else {
            problem = "The host refused to send “\(item.title)”. Open Playloft, sign in again and retry."
            return
        }
        do {
            // The file is gone as soon as this function returns.
            try? FileManager.default.removeItem(at: url(for: item))
            try FileManager.default.moveItem(at: location, to: url(for: item))
            items.removeAll { $0.id == item.id }
            items.append(item)
            write()
        } catch {
            problem = "“\(item.title)” couldn’t be saved: \(error.localizedDescription)"
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard let item = Self.item(of: task) else { return }
        active[item.id] = nil
        if let error, (error as NSError).code != NSURLErrorCancelled {
            problem = "“\(item.title)” stopped downloading: \(error.localizedDescription)"
        }
    }

    func urlSessionDidFinishEvents(forBackgroundURLSession session: URLSession) {
        finishedInBackground?()
        finishedInBackground = nil
    }
}

struct SavedScreen: View {
    @ObservedObject private var store = SavedStore.shared
    @Environment(\.dismiss) private var dismiss
    @State private var playing: SavedItem?

    var body: some View {
        NavigationStack {
            List {
                if let problem = store.problem {
                    Text(problem).foregroundStyle(Color.signal).listRowBackground(Color.raised)
                }
                let running = store.active.values.sorted { $0.item.title < $1.item.title }
                if !running.isEmpty {
                    Section("Downloading") {
                        ForEach(running) { entry in
                            HStack {
                                VStack(alignment: .leading, spacing: 6) {
                                    Text(entry.item.title).font(.headline)
                                    if entry.fraction > 0 {
                                        ProgressView(value: min(entry.fraction, 1))
                                    } else {
                                        Text(entry.fraction < 0 ? "Converting and downloading…" : "Starting…")
                                            .font(.footnote).foregroundStyle(.secondary)
                                    }
                                }
                                Spacer()
                                Button("Cancel") { store.cancel(entry.item) }.buttonStyle(.borderless)
                            }
                        }
                    }
                    .listRowBackground(Color.raised)
                }
                section("Videos", store.items.filter { $0.kind != "audio" })
                section("Music", store.items.filter { $0.kind == "audio" })
                if store.items.isEmpty && running.isEmpty {
                    Text("Nothing saved yet. In a movie’s or song’s ••• menu, choose Save on This iPhone. It then plays without a connection.")
                        .foregroundStyle(.secondary)
                        .listRowBackground(Color.raised)
                }
            }
            .scrollContentBackground(.hidden)
            .background(Color.ground)
            .navigationTitle("Saved on This iPhone")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() } }
        }
        .tint(.signal)
        .preferredColorScheme(.dark)
        .fullScreenCover(item: $playing) { item in
            SavedPlayer(item: item, queue: store.items.filter { $0.kind == "audio" }).ignoresSafeArea()
        }
    }

    @ViewBuilder
    private func section(_ title: String, _ items: [SavedItem]) -> some View {
        if !items.isEmpty {
            Section(title) {
                ForEach(items) { item in
                    Button { playing = item } label: {
                        Label {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(item.title).font(.headline).foregroundStyle(Color.primary)
                                if !item.subtitle.isEmpty {
                                    Text(item.subtitle).font(.subheadline).foregroundStyle(Color.secondary)
                                }
                            }
                        } icon: {
                            Image(systemName: item.kind == "audio" ? "music.note" : "film")
                        }
                    }
                }
                .onDelete { offsets in offsets.map { items[$0] }.forEach(store.remove) }
            }
            .listRowBackground(Color.raised)
        }
    }
}

/// Apple's own player: a video from where it was left, or a track followed by the rest of the saved music.
struct SavedPlayer: UIViewControllerRepresentable {
    let item: SavedItem
    let queue: [SavedItem]

    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let list = item.kind == "audio" ? Array(queue.drop(while: { $0.id != item.id })) : [item]
        let player = AVQueuePlayer(items: list.map { saved in
            let entry = AVPlayerItem(url: SavedStore.shared.url(for: saved))
            entry.externalMetadata = [metadata(.commonIdentifierTitle, saved.title), metadata(.commonIdentifierArtist, saved.subtitle)]
            return entry
        })
        if item.kind != "audio" && item.position > 5 {
            player.seek(to: CMTime(seconds: item.position, preferredTimescale: 600))
        }
        let controller = AVPlayerViewController()
        controller.player = player
        controller.allowsPictureInPicturePlayback = true
        try? AVAudioSession.sharedInstance().setActive(true)
        player.play()
        return controller
    }

    func updateUIViewController(_ controller: AVPlayerViewController, context: Context) {}

    func makeCoordinator() -> SavedItem { item }

    static func dismantleUIViewController(_ controller: AVPlayerViewController, coordinator item: SavedItem) {
        guard let player = controller.player else { return }
        player.pause()
        if item.kind != "audio" {
            let now = player.currentTime().seconds
            let length = player.currentItem?.duration.seconds ?? .nan
            // Start over next time when it was as good as finished, or has ended.
            SavedStore.shared.remember(length.isFinite && now < length - 30 ? now : 0, for: item)
        }
    }

    private func metadata(_ id: AVMetadataIdentifier, _ value: String) -> AVMetadataItem {
        let entry = AVMutableMetadataItem()
        entry.identifier = id
        entry.value = value as NSString
        entry.extendedLanguageTag = "und"
        return entry
    }
}
