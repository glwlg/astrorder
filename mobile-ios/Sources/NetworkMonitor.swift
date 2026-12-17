import Foundation
import Network
import Combine

/// Observes Wi-Fi / 5G transitions and offline -> online recoveries via NWPathMonitor
/// so the WebView can seamlessly reconnect Astrorder's SSE/WebSocket streams.
@MainActor
final class NetworkMonitor: ObservableObject {
    static let shared = NetworkMonitor()

    @Published private(set) var isOnline: Bool = true
    @Published private(set) var interfaceType: String = "wifi"

    var onNetworkChanged: ((Bool, String, Bool) -> Void)?

    private let monitor = NWPathMonitor()
    private let queue = DispatchQueue(label: "dev.astrorder.network-monitor")
    private var hasStarted = false

    private init() {}

    func start() {
        guard !hasStarted else { return }
        hasStarted = true
        monitor.pathUpdateHandler = { [weak self] path in
            let online = path.status == .satisfied
            let kind: String
            if !online {
                kind = "none"
            } else if path.usesInterfaceType(.wifi) {
                kind = "wifi"
            } else if path.usesInterfaceType(.cellular) {
                kind = "cellular"
            } else if path.usesInterfaceType(.wiredEthernet) {
                kind = "wired"
            } else {
                kind = "other"
            }

            Task { @MainActor [weak self] in
                guard let self else { return }
                let wasOffline = !self.isOnline
                let changed = (self.isOnline != online) || (self.interfaceType != kind)
                self.isOnline = online
                self.interfaceType = kind
                if changed {
                    self.onNetworkChanged?(online, kind, wasOffline && online)
                }
            }
        }
        monitor.start(queue: queue)
    }

    var displayLabel: String {
        switch interfaceType {
        case "wifi": return "Wi-Fi"
        case "cellular": return "蜂窝网络"
        case "wired": return "有线网络"
        case "none": return "离线"
        default: return isOnline ? "已联网" : "离线"
        }
    }
}
