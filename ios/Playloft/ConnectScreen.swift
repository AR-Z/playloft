import Network
import SwiftUI

/// Lists the hosts that announce themselves on this network.
final class HostFinder: ObservableObject {
    struct Found: Identifiable {
        let id: String
        let endpoint: NWEndpoint
    }

    @Published var hosts: [Found] = []
    @Published var blocked = false
    private var browser: NWBrowser?

    func start() {
        stop()
        let browser = NWBrowser(for: .bonjour(type: "_playloft._tcp", domain: nil), using: .tcp)
        browser.browseResultsChangedHandler = { [weak self] results, _ in
            self?.hosts = results.compactMap { result in
                guard case let .service(name, _, _, _) = result.endpoint else { return nil }
                return Found(id: name, endpoint: result.endpoint)
            }.sorted { $0.id < $1.id }
        }
        browser.stateUpdateHandler = { [weak self] state in
            if case .waiting = state { self?.blocked = true }
            if case .ready = state { self?.blocked = false }
        }
        browser.start(queue: .main)
        self.browser = browser
    }

    func stop() {
        browser?.cancel()
        browser = nil
    }

    /// Bonjour gives a name; connecting once reveals the address behind it.
    func resolve(_ endpoint: NWEndpoint, done: @escaping (URL?) -> Void) {
        let options = NWParameters.tcp
        if let ip = options.defaultProtocolStack.internetProtocol as? NWProtocolIP.Options {
            ip.version = .v4
        }
        let connection = NWConnection(to: endpoint, using: options)
        var finished = false
        let finish: (URL?) -> Void = { url in
            guard !finished else { return }
            finished = true
            connection.cancel()
            done(url)
        }
        connection.stateUpdateHandler = { state in
            switch state {
            case .ready:
                guard case let .hostPort(host, port)? = connection.currentPath?.remoteEndpoint else { return finish(nil) }
                let address = "\(host)".split(separator: "%").first.map(String.init) ?? ""
                finish(URL(string: "http://\(address):\(port.rawValue)"))
            case .failed, .cancelled:
                finish(nil)
            default:
                break
            }
        }
        connection.start(queue: .main)
        DispatchQueue.main.asyncAfter(deadline: .now() + 6) { finish(nil) }
    }
}

struct ConnectScreen: View {
    let connect: (URL) -> Void
    @StateObject private var finder = HostFinder()
    @State private var address = ""
    @State private var problem: String?
    @State private var connecting: String?
    @State private var showingSaved = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    ForEach(finder.hosts) { host in
                        Button { open(host) } label: {
                            HStack {
                                Text(host.id).font(.headline)
                                Spacer()
                                if connecting == host.id { ProgressView() }
                            }
                        }
                    }
                    if finder.hosts.isEmpty {
                        Text(finder.blocked
                            ? "Playloft can’t look around your network. Turn on Local Network for Playloft in the Settings app."
                            : "Looking for hosts… Open Playloft on your computer, and join the same Wi-Fi.")
                            .foregroundStyle(.secondary)
                    }
                } header: { Text("On This Network") }
                .listRowBackground(Color.raised)

                Section {
                    TextField("192.168.1.20:8787", text: $address)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onSubmit(openTyped)
                        .accessibilityLabel("Host address")
                    Button("Connect", action: openTyped).disabled(address.isEmpty)
                } header: { Text("Another Address") } footer: {
                    Text(problem ?? "For a VPS, enter its full https address.")
                        .foregroundStyle(problem == nil ? Color.secondary : Color.signal)
                }
                .listRowBackground(Color.raised)
            }
            .scrollContentBackground(.hidden)
            .background(Color.ground)
            .navigationTitle("Choose a Host")
            .toolbar { Button("Saved") { showingSaved = true }.accessibilityLabel("Saved on This iPhone") }
        }
        .tint(.signal)
        .preferredColorScheme(.dark)
        .sheet(isPresented: $showingSaved) { SavedScreen() }
        .onAppear(perform: finder.start)
        .onDisappear(perform: finder.stop)
    }

    private func open(_ host: HostFinder.Found) {
        connecting = host.id
        problem = nil
        finder.resolve(host.endpoint) { url in
            connecting = nil
            if let url { connect(url) } else { problem = "\(host.id) didn’t answer. Check that Playloft is still open there." }
        }
    }

    private func openTyped() {
        let text = address.trimmingCharacters(in: .whitespaces)
        let full = text.contains("://") ? text : "http://\(text)"
        guard let url = URL(string: full), url.host != nil, ["http", "https"].contains(url.scheme?.lowercased() ?? "") else {
            problem = "That isn’t a complete address. Try one like 192.168.1.20:8787."
            return
        }
        connect(url)
    }
}
