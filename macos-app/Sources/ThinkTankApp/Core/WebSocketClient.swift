import Foundation

@MainActor
final class WebSocketClient: ObservableObject {
    @Published private(set) var isConnected: Bool = false
    var onEvent: ((StreamEnvelope) -> Void)?
    var onReconnect: (() -> Void)?

    private var task: URLSessionWebSocketTask?
    private let session = URLSession(configuration: .default)
    private var lastPort: Int?
    private var lastAuthToken: String = ""
    private var shouldReconnect: Bool = false
    private var hasConnectedOnce: Bool = false
    private var reconnectAttempt: Int = 0
    private var reconnectTask: Task<Void, Never>?

    func connect(port: Int, authToken: String = "") {
        lastPort = port
        lastAuthToken = authToken
        shouldReconnect = true
        reconnectTask?.cancel()
        reconnectTask = nil
        openConnection(port: port, authToken: authToken, isReconnect: false)
    }

    func disconnect() {
        shouldReconnect = false
        reconnectTask?.cancel()
        reconnectTask = nil
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        isConnected = false
    }

    func sendPingAction() {
        let payload = #"{"action":"ping"}"#
        task?.send(.string(payload)) { _ in }
    }

    private func openConnection(port: Int, authToken: String, isReconnect: Bool) {
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        guard let url = URL(string: "ws://127.0.0.1:\(port)/api/v1/ws") else { return }
        var req = URLRequest(url: url)
        if !authToken.isEmpty {
            req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }
        let wsTask = session.webSocketTask(with: req)
        self.task = wsTask
        wsTask.resume()
        isConnected = true
        reconnectAttempt = 0
        sendPingAction()
        if isReconnect && hasConnectedOnce {
            onReconnect?()
        }
        hasConnectedOnce = true
        listen(wsTask)
    }

    private func listen(_ wsTask: URLSessionWebSocketTask) {
        wsTask.receive { [weak self] result in
            Task { @MainActor [weak self] in
                guard let self, self.task === wsTask else { return }
                switch result {
                case .success(let message):
                    if case .string(let text) = message,
                       let data = text.data(using: .utf8),
                       let envelope = try? JSONDecoder().decode(StreamEnvelope.self, from: data) {
                        self.onEvent?(envelope)
                    }
                    self.listen(wsTask)
                case .failure:
                    self.isConnected = false
                    self.scheduleReconnect()
                }
            }
        }
    }

    private func scheduleReconnect() {
        guard shouldReconnect, let port = lastPort else { return }
        reconnectTask?.cancel()
        reconnectAttempt = min(reconnectAttempt + 1, 6)
        let delayMS = min(5000, 350 * (1 << (reconnectAttempt - 1)))
        let token = lastAuthToken
        reconnectTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMS))
            guard !Task.isCancelled, let self, self.shouldReconnect else { return }
            self.openConnection(port: port, authToken: token, isReconnect: true)
        }
    }
}
