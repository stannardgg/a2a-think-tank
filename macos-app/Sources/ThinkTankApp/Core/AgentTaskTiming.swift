import Foundation

struct TaskRunModel: Codable, Identifiable, Equatable, Sendable {
    let id: String
    let messageID: String
    let agentID: String
    let status: String
    let latencyMS: Int64
    let startedAt: String?
    let finishedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, status
        case messageID = "message_id"
        case agentID = "agent_id"
        case latencyMS = "latency_ms"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        messageID = try c.decodeIfPresent(String.self, forKey: .messageID) ?? ""
        agentID = try c.decodeIfPresent(String.self, forKey: .agentID) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "completed"
        latencyMS = try c.decodeIfPresent(Int64.self, forKey: .latencyMS) ?? 0
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
    }
}

struct TaskRunListResponse: Codable, Sendable {
    let items: [TaskRunModel]
}

enum AgentTaskStatus: String, Codable, Equatable, Sendable {
    case pending
    case running
    case awaitingApproval
    case completed
    case timedOut
    case failed
    case canceled
    case inputRequired

    var isActive: Bool {
        switch self {
        case .pending, .running, .awaitingApproval:
            return true
        case .completed, .timedOut, .failed, .canceled, .inputRequired:
            return false
        }
    }

    var displayLabel: String {
        switch self {
        case .pending: return "排队中"
        case .running: return "处理中"
        case .awaitingApproval: return "待批准确认"
        case .completed: return "已完成"
        case .timedOut: return "超时兜底"
        case .failed: return "失败"
        case .canceled: return "已停止"
        case .inputRequired: return "需补充信息"
        }
    }

    static func fromBackendStatus(_ raw: String) -> AgentTaskStatus {
        switch raw.lowercased() {
        case "pending", "submitted":
            return .pending
        case "streaming", "working", "running":
            return .running
        case "awaiting_approval":
            return .awaitingApproval
        case "timed_out", "timeout":
            return .timedOut
        case "failed":
            return .failed
        case "canceled", "cancelled":
            return .canceled
        case "input_required", "input-required":
            return .inputRequired
        default:
            return .completed
        }
    }
}

struct AgentTaskTimingRecord: Identifiable, Equatable, Sendable {
    let id: String // messageID
    let conversationID: String
    var conversationTitle: String
    var conversationType: String
    let messageID: String
    var taskRunID: String?
    let agentID: String
    var agentName: String
    var agentAvatar: String
    var roundID: String
    var startedAt: Date
    var finishedAt: Date?
    var reportedLatencyMS: Int64?
    var status: AgentTaskStatus
    var currentActivity: String?
    var outputChars: Int
    var toolStepCount: Int
    var completedToolSteps: Int
    var errorMessage: String?

    func elapsedSeconds(at now: Date = Date()) -> TimeInterval {
        if !status.isActive, let ms = reportedLatencyMS, ms > 0 {
            return Double(ms) / 1000.0
        }
        let end = status.isActive ? now : (finishedAt ?? now)
        return max(0, end.timeIntervalSince(startedAt))
    }
}

struct ConversationAgentTimingItem: Identifiable, Equatable, Sendable {
    let agentID: String
    let agentName: String
    let agentAvatar: String
    let isOrchestrator: Bool
    let latestRecord: AgentTaskTimingRecord?
    let completedRunCount: Int
    let averageDurationSeconds: TimeInterval?

    var id: String { agentID }

    var isActive: Bool {
        latestRecord?.status.isActive ?? false
    }
}

struct GlobalTaskProgressSnapshot: Equatable, Sendable {
    let activeTasks: [AgentTaskTimingRecord]
    let activeRoundTasks: [AgentTaskTimingRecord]
    let runningCount: Int
    let awaitingApprovalCount: Int
    let completedInActiveRounds: Int
    let totalInActiveRounds: Int
    let earliestActiveStart: Date?

    var isActive: Bool {
        runningCount > 0 || awaitingApprovalCount > 0
    }

    var progressFraction: Double? {
        guard totalInActiveRounds > 1 else { return nil }
        return min(1.0, max(0.0, Double(completedInActiveRounds) / Double(totalInActiveRounds)))
    }

    static let empty = GlobalTaskProgressSnapshot(
        activeTasks: [],
        activeRoundTasks: [],
        runningCount: 0,
        awaitingApprovalCount: 0,
        completedInActiveRounds: 0,
        totalInActiveRounds: 0,
        earliestActiveStart: nil
    )
}

enum TaskDurationFormatter {
    /// Real-time ticking display (0.1s resolution, monospaced-friendly).
    static func liveString(seconds: TimeInterval) -> String {
        let clamped = max(0, seconds)
        if clamped < 60 {
            return String(format: "%.1fs", clamped)
        }
        let totalSecs = Int(clamped)
        let mins = (totalSecs % 3600) / 60
        let secs = clamped - Double((totalSecs / 60) * 60)
        if clamped < 3600 {
            return String(format: "%dm %04.1fs", mins, secs)
        }
        let hours = totalSecs / 3600
        let remSecs = totalSecs % 60
        return String(format: "%dh %02dm %02ds", hours, mins, remSecs)
    }

    /// Completed / historical duration display.
    static func finalString(seconds: TimeInterval) -> String {
        let clamped = max(0, seconds)
        if clamped < 1.0 {
            let ms = Int((clamped * 1000).rounded())
            return "\(max(1, ms))ms"
        }
        if clamped < 60 {
            return String(format: "%.1fs", clamped)
        }
        let totalSecs = Int(clamped)
        let mins = (totalSecs % 3600) / 60
        let secs = clamped - Double((totalSecs / 60) * 60)
        if clamped < 3600 {
            return String(format: "%dm %04.1fs", mins, secs)
        }
        let hours = totalSecs / 3600
        let remSecs = totalSecs % 60
        return String(format: "%dh %02dm %02ds", hours, mins, remSecs)
    }

    static func finalString(latencyMS: Int64) -> String {
        finalString(seconds: Double(max(0, latencyMS)) / 1000.0)
    }

    /// Ultra-compact 1-second resolution format for the macOS top menu bar.
    static func menuBarCompactString(seconds: TimeInterval) -> String {
        let totalSecs = max(0, Int(seconds.rounded(.down)))
        if totalSecs < 60 {
            return "\(totalSecs)s"
        }
        let mins = (totalSecs % 3600) / 60
        let secs = totalSecs % 60
        if totalSecs < 3600 {
            return String(format: "%dm%02ds", mins, secs)
        }
        let hours = totalSecs / 3600
        return String(format: "%dh%02dm", hours, mins)
    }

    static func parseISODate(_ raw: String?) -> Date? {
        guard let raw, !raw.isEmpty else { return nil }
        let isoFrac = ISO8601DateFormatter()
        isoFrac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = isoFrac.date(from: raw) {
            return d
        }
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]
        return iso.date(from: raw)
    }
}
