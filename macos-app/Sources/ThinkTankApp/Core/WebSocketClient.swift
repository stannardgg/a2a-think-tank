import Foundation

@MainActor
final class WebSocketClient: ObservableObject {
    @Published private(set) var isConnected: Bool = false
    var onEvent: ((StreamEnvelope) -> Void)?
    var onReconnect: (() -> Void)?
    /// Called when a conversation may have missed events (sequence gap or server resync signal).
    var onResync: ((String) -> Void)?

    private var task: URLSessionWebSocketTask?
    private let session = URLSession(configuration: .default)
    private var lastPort: Int?
    private var lastAuthToken: String = ""
    private var shouldReconnect: Bool = false
    private var hasConnectedOnce: Bool = false
    private var reconnectAttempt: Int = 0
    private var reconnectTask: Task<Void, Never>?
    /// Highest sequence number observed per conversation; used to resume after reconnects.
    private var lastSeqByConversation: [String: Int64] = [:]
    /// True until the first frame arrives on the current socket, proving the connection is usable.
    private var awaitingFirstFrame: Bool = false
    private var pendingReconnectCallback: Bool = false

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
        awaitingFirstFrame = false
        pendingReconnectCallback = false
    }

    func sendPingAction() {
        let payload = #"{"action":"ping"}"#
        task?.send(.string(payload)) { _ in }
    }

    /// Sends a reconnect replay request for a conversation without narrowing the global subscription.
    private func sendReplay(conversationID: String, lastSeq: Int64) {
        let payload: [String: Any] = [
            "action": "replay",
            "conversation_id": conversationID,
            "last_seq": lastSeq
        ]
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
              let text = String(data: data, encoding: .utf8) else { return }
        task?.send(.string(text)) { _ in }
    }

    private func replayTrackedConversations() {
        // Bound the replay fan-out; the oldest tracked conversations are least likely to be active.
        let entries = lastSeqByConversation.sorted { $0.value > $1.value }.prefix(64)
        for (convID, seq) in entries where seq > 0 {
            sendReplay(conversationID: convID, lastSeq: seq)
        }
    }

    private func openConnection(port: Int, authToken: String, isReconnect: Bool) {
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        // Do not report connected (or reset backoff) until the server actually sends a frame.
        isConnected = false
        awaitingFirstFrame = true
        pendingReconnectCallback = isReconnect && hasConnectedOnce
        guard let url = URL(string: "ws://127.0.0.1:\(port)/api/v1/ws") else { return }
        var req = URLRequest(url: url)
        if !authToken.isEmpty {
            req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }
        let wsTask = session.webSocketTask(with: req)
        self.task = wsTask
        wsTask.resume()
        listen(wsTask)
    }

    private func markConnectedIfNeeded() {
        guard awaitingFirstFrame else { return }
        awaitingFirstFrame = false
        reconnectAttempt = 0
        isConnected = true
        if pendingReconnectCallback {
            pendingReconnectCallback = false
            onReconnect?()
            replayTrackedConversations()
        }
        hasConnectedOnce = true
    }

    /// Returns false when the event is a duplicate that was already applied.
    private func acceptSequence(for env: StreamEnvelope) -> Bool {
        guard env.event != "pong" && env.event != "resync_required",
              let convID = env.conversationID, !convID.isEmpty,
              let seq = env.seq, seq > 0 else {
            return true
        }
        if let last = lastSeqByConversation[convID] {
            if seq <= last {
                return false
            }
            if seq > last + 1 {
                onResync?(convID)
            }
        }
        lastSeqByConversation[convID] = seq
        return true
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
                        self.markConnectedIfNeeded()
                        if envelope.event == "resync_required" {
                            if let convID = envelope.conversationID, !convID.isEmpty {
                                if let latest = envelope.seq, latest >= 0 {
                                    self.lastSeqByConversation[convID] = latest
                                }
                                self.onResync?(convID)
                            }
                        } else if self.acceptSequence(for: envelope) {
                            self.onEvent?(envelope)
                        }
                    } else {
                        // Any frame (even pong) proves the socket is alive.
                        self.markConnectedIfNeeded()
                    }
                    self.listen(wsTask)
                case .failure:
                    if self.task === wsTask {
                        self.isConnected = false
                        self.awaitingFirstFrame = false
                        self.pendingReconnectCallback = false
                        self.scheduleReconnect()
                    }
                }
            }
        }
    }

    private func scheduleReconnect() {
        guard shouldReconnect, let port = lastPort else { return }
        reconnectTask?.cancel()
        reconnectAttempt = min(reconnectAttempt + 1, 6)
        let baseDelayMS = min(5000, 350 * (1 << (reconnectAttempt - 1)))
        // +/-15% jitter avoids synchronized reconnect storms after a backend restart.
        let jitterMS = Int.random(in: 0...(max(1, baseDelayMS * 15 / 100)))
        let delayMS = baseDelayMS + jitterMS
        let token = lastAuthToken
        reconnectTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMS))
            guard !Task.isCancelled, let self, self.shouldReconnect else { return }
            self.openConnection(port: port, authToken: token, isReconnect: true)
        }
    }
}
