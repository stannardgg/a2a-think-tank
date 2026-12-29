import Foundation

@MainActor
final class WebSocketClient: ObservableObject {
    @Published private(set) var isConnected: Bool = false
    var onEvent: ((StreamEnvelope) -> Void)?

    private var task: URLSessionWebSocketTask?
    private let session = URLSession(configuration: .default)

    func connect(port: Int, authToken: String = "") {
        disconnect()
        guard let url = URL(string: "ws://127.0.0.1:\(port)/api/v1/ws") else { return }
        var req = URLRequest(url: url)
        if !authToken.isEmpty {
            req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }
        let wsTask = session.webSocketTask(with: req)
        self.task = wsTask
        wsTask.resume()
        isConnected = true
        sendPingAction()
        listen(wsTask)
    }

    func disconnect() {
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        isConnected = false
    }

    func sendPingAction() {
        let payload = #"{"action":"ping"}"#
        task?.send(.string(payload)) { _ in }
    }

    private func listen(_ wsTask: URLSessionWebSocketTask) {
        wsTask.receive { [weak self] result in
            Task { @MainActor [weak self] in
                guard let self else { return }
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
                }
            }
        }
    }
}
