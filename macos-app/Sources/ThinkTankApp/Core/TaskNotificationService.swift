import AppKit
import Foundation
import UserNotifications

struct NotificationSoundOption: Identifiable, Equatable, Sendable {
    let id: String
    let displayName: String

    static let all: [NotificationSoundOption] = [
        NotificationSoundOption(id: "Glass", displayName: "清脆玻璃 (Glass)"),
        NotificationSoundOption(id: "Hero", displayName: "明亮提示 (Hero)"),
        NotificationSoundOption(id: "Ping", displayName: "轻盈叮咚 (Ping)"),
        NotificationSoundOption(id: "Pop", displayName: "气泡轻响 (Pop)"),
        NotificationSoundOption(id: "Purr", displayName: "柔和共鸣 (Purr)"),
        NotificationSoundOption(id: "Submarine", displayName: "深沉回响 (Submarine)"),
        NotificationSoundOption(id: "Tink", displayName: "清雅轻敲 (Tink)"),
        NotificationSoundOption(id: "Bottle", displayName: "清亮木音 (Bottle)"),
        NotificationSoundOption(id: "Basso", displayName: "低沉提示 (Basso)")
    ]

    static func displayName(for id: String) -> String {
        all.first(where: { $0.id == id })?.displayName ?? id
    }
}

struct TaskNotificationPreferences: Codable, Equatable, Sendable {
    var menuBarProgressEnabled: Bool = true
    var completionNotificationEnabled: Bool = true
    var notifyOnlyWhenBackground: Bool = false
    var completionSoundEnabled: Bool = true
    var completionSoundName: String = "Glass"
    var approvalSoundEnabled: Bool = true
    var approvalSoundName: String = "Ping"
    var completionSoundVolume: Double = 0.85

    var anySoundEnabled: Bool {
        completionSoundEnabled || approvalSoundEnabled
    }

    init(
        menuBarProgressEnabled: Bool = true,
        completionNotificationEnabled: Bool = true,
        notifyOnlyWhenBackground: Bool = false,
        completionSoundEnabled: Bool = true,
        completionSoundName: String = "Glass",
        approvalSoundEnabled: Bool = true,
        approvalSoundName: String = "Ping",
        completionSoundVolume: Double = 0.85
    ) {
        self.menuBarProgressEnabled = menuBarProgressEnabled
        self.completionNotificationEnabled = completionNotificationEnabled
        self.notifyOnlyWhenBackground = notifyOnlyWhenBackground
        self.completionSoundEnabled = completionSoundEnabled
        self.completionSoundName = completionSoundName
        self.approvalSoundEnabled = approvalSoundEnabled
        self.approvalSoundName = approvalSoundName
        self.completionSoundVolume = completionSoundVolume
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        menuBarProgressEnabled = try c.decodeIfPresent(Bool.self, forKey: .menuBarProgressEnabled) ?? true
        completionNotificationEnabled = try c.decodeIfPresent(Bool.self, forKey: .completionNotificationEnabled) ?? true
        notifyOnlyWhenBackground = try c.decodeIfPresent(Bool.self, forKey: .notifyOnlyWhenBackground) ?? false
        completionSoundEnabled = try c.decodeIfPresent(Bool.self, forKey: .completionSoundEnabled) ?? true
        completionSoundName = try c.decodeIfPresent(String.self, forKey: .completionSoundName) ?? "Glass"
        approvalSoundEnabled = try c.decodeIfPresent(Bool.self, forKey: .approvalSoundEnabled) ?? completionSoundEnabled
        approvalSoundName = try c.decodeIfPresent(String.self, forKey: .approvalSoundName) ?? "Ping"
        completionSoundVolume = try c.decodeIfPresent(Double.self, forKey: .completionSoundVolume) ?? 0.85
    }
}

struct ApprovalNotificationNotice: Identifiable, Equatable, Sendable {
    let id: UUID
    let approvalID: String?
    let conversationID: String
    let conversationTitle: String
    let conversationType: String
    let agentName: String
    let toolDisplayName: String
    let createdAt: Date

    init(
        id: UUID = UUID(),
        approvalID: String? = nil,
        conversationID: String,
        conversationTitle: String,
        conversationType: String,
        agentName: String,
        toolDisplayName: String,
        createdAt: Date = Date()
    ) {
        self.id = id
        self.approvalID = approvalID
        self.conversationID = conversationID
        self.conversationTitle = conversationTitle
        self.conversationType = conversationType
        self.agentName = agentName
        self.toolDisplayName = toolDisplayName
        self.createdAt = createdAt
    }
}

struct TaskCompletionSummary: Identifiable, Equatable, Sendable {
    let id: UUID
    let conversationID: String
    let conversationTitle: String
    let conversationType: String
    let agentNames: [String]
    let succeeded: Bool
    let failedCount: Int
    let totalDurationSeconds: TimeInterval
    let previewText: String
    let completedAt: Date

    init(
        id: UUID = UUID(),
        conversationID: String,
        conversationTitle: String,
        conversationType: String,
        agentNames: [String],
        succeeded: Bool,
        failedCount: Int = 0,
        totalDurationSeconds: TimeInterval,
        previewText: String,
        completedAt: Date = Date()
    ) {
        self.id = id
        self.conversationID = conversationID
        self.conversationTitle = conversationTitle
        self.conversationType = conversationType
        self.agentNames = agentNames
        self.succeeded = succeeded
        self.failedCount = failedCount
        self.totalDurationSeconds = totalDurationSeconds
        self.previewText = previewText
        self.completedAt = completedAt
    }

    var headlineTitle: String {
        let baseTitle = conversationTitle.isEmpty ? "对话任务" : conversationTitle
        if succeeded {
            return "任务已完成 · \(baseTitle)"
        }
        return "任务执行异常 · \(baseTitle)"
    }

    var subtitleText: String {
        let dur = TaskDurationFormatter.finalString(seconds: totalDurationSeconds)
        if agentNames.count > 1 {
            if failedCount > 0 {
                return "\(agentNames.count) 位 Agent（\(failedCount) 项失败）· 耗时 \(dur)"
            }
            return "\(agentNames.count) 位 Agent 已完成 · 耗时 \(dur)"
        }
        if let first = agentNames.first, !first.isEmpty {
            return "\(first) · 耗时 \(dur)"
        }
        return "总耗时 \(dur)"
    }
}

@MainActor
final class TaskNotificationService: NSObject, ObservableObject {
    static let preferencesStorageKey = "ThinkTank.TaskNotificationPreferences.v1"

    @Published var preferences: TaskNotificationPreferences {
        didSet {
            if oldValue != preferences {
                persistPreferences()
                onPreferencesChanged?(preferences)
            }
        }
    }
    @Published private(set) var authorizationStatus: UNAuthorizationStatus = .notDetermined
    @Published private(set) var recentCompletions: [TaskCompletionSummary] = []

    var onOpenConversation: (@MainActor (String, String) -> Void)?
    var onPreferencesChanged: (@MainActor (TaskNotificationPreferences) -> Void)?
    var onCompletionVisualFallback: (@MainActor (TaskCompletionSummary) -> Void)?
    var onApprovalVisualFallback: (@MainActor (ApprovalNotificationNotice) -> Void)?

    private var activeSound: NSSound?
    private var hasConfiguredCenter: Bool = false

    var isRunningInAppBundle: Bool {
        Bundle.main.bundleURL.pathExtension == "app" && Bundle.main.bundleIdentifier != nil
    }

    override init() {
        if let data = UserDefaults.standard.data(forKey: Self.preferencesStorageKey),
           let decoded = try? JSONDecoder().decode(TaskNotificationPreferences.self, from: data) {
            self.preferences = decoded
        } else {
            self.preferences = TaskNotificationPreferences()
        }
        super.init()
    }

    func prepareNotifications() {
        guard isRunningInAppBundle else { return }
        let center = UNUserNotificationCenter.current()
        if !hasConfiguredCenter {
            center.delegate = self
            hasConfiguredCenter = true
        }
        center.getNotificationSettings { [weak self] settings in
            let status = settings.authorizationStatus
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.authorizationStatus = status
                if status == .notDetermined {
                    self.requestAuthorization()
                }
            }
        }
    }

    func requestAuthorization() {
        guard isRunningInAppBundle else { return }
        let center = UNUserNotificationCenter.current()
        center.requestAuthorization(options: [.alert, .sound, .badge]) { [weak self] _, _ in
            Task { @MainActor [weak self] in
                self?.refreshAuthorizationStatus()
            }
        }
    }

    func refreshAuthorizationStatus() {
        guard isRunningInAppBundle else { return }
        UNUserNotificationCenter.current().getNotificationSettings { [weak self] settings in
            let status = settings.authorizationStatus
            Task { @MainActor [weak self] in
                self?.authorizationStatus = status
            }
        }
    }

    func openSystemNotificationSettings() {
        if let url = URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension") {
            NSWorkspace.shared.open(url)
        }
    }

    func playCompletionSound(isFailure: Bool = false) {
        guard preferences.completionSoundEnabled else { return }
        let soundName = isFailure ? "Basso" : preferences.completionSoundName
        playSound(named: soundName, volume: preferences.completionSoundVolume)
    }

    func playApprovalSound() {
        guard preferences.approvalSoundEnabled else { return }
        playSound(named: preferences.approvalSoundName, volume: preferences.completionSoundVolume)
    }

    func previewSound(named soundName: String? = nil, volume: Double? = nil) {
        playSound(
            named: soundName ?? preferences.completionSoundName,
            volume: volume ?? preferences.completionSoundVolume
        )
    }

    func previewApprovalSound(named soundName: String? = nil, volume: Double? = nil) {
        playSound(
            named: soundName ?? preferences.approvalSoundName,
            volume: volume ?? preferences.completionSoundVolume
        )
    }

    private func playSound(named name: String, volume: Double) {
        let clampedVolume = Float(min(max(volume, 0.05), 1.0))
        activeSound?.stop()

        let resolved: NSSound?
        if let byName = NSSound(named: NSSound.Name(name))?.copy() as? NSSound {
            resolved = byName
        } else if let byPath = NSSound(contentsOfFile: "/System/Library/Sounds/\(name).aiff", byReference: true) {
            resolved = byPath
        } else if let fallback = NSSound(contentsOfFile: "/System/Library/Sounds/Glass.aiff", byReference: true) {
            resolved = fallback
        } else {
            resolved = nil
        }

        if let sound = resolved {
            sound.volume = clampedVolume
            activeSound = sound
            if !sound.play() {
                NSSound.beep()
            }
        } else {
            NSSound.beep()
        }
    }

    func notifyTaskCompleted(_ summary: TaskCompletionSummary, forceAlert: Bool = false) {
        recentCompletions.insert(summary, at: 0)
        if recentCompletions.count > 15 {
            recentCompletions = Array(recentCompletions.prefix(15))
        }

        let appIsActive = NSApp?.isActive ?? false
        let shouldAlertUser = forceAlert || !preferences.notifyOnlyWhenBackground || !appIsActive

        if shouldAlertUser && preferences.completionSoundEnabled {
            playCompletionSound(isFailure: !summary.succeeded)
        }

        guard preferences.completionNotificationEnabled && shouldAlertUser else {
            return
        }

        if isRunningInAppBundle {
            let content = UNMutableNotificationContent()
            content.title = summary.headlineTitle
            content.subtitle = summary.subtitleText
            content.body = summary.previewText.isEmpty
                ? (summary.succeeded ? "点击返回应用查看完整回复" : "请返回应用查看错误详情")
                : summary.previewText
            // Sound is played directly via NSSound with user-selected sound & volume to avoid double chime.
            content.userInfo = [
                "conversation_id": summary.conversationID,
                "conversation_type": summary.conversationType
            ]

            let req = UNNotificationRequest(
                identifier: "thinktank.task.done.\(summary.id.uuidString)",
                content: content,
                trigger: nil
            )
            UNUserNotificationCenter.current().add(req) { _ in }
        }

        // Also deliver an in-app visual fallback banner/toast when appropriate.
        onCompletionVisualFallback?(summary)
    }

    func notifyApprovalRequired(
        approvalID: String? = nil,
        conversationID: String,
        conversationTitle: String,
        conversationType: String,
        agentName: String,
        toolDisplayName: String,
        forceAlert: Bool = false
    ) {
        let notice = ApprovalNotificationNotice(
            approvalID: approvalID,
            conversationID: conversationID,
            conversationTitle: conversationTitle,
            conversationType: conversationType,
            agentName: agentName,
            toolDisplayName: toolDisplayName
        )

        let appIsActive = NSApp?.isActive ?? false
        let shouldAlertUser = forceAlert || !preferences.notifyOnlyWhenBackground || !appIsActive

        if shouldAlertUser && preferences.approvalSoundEnabled {
            playApprovalSound()
        }

        guard preferences.completionNotificationEnabled && shouldAlertUser else {
            return
        }

        if isRunningInAppBundle {
            let content = UNMutableNotificationContent()
            content.title = "等待操作确认 · \(agentName)"
            content.subtitle = conversationTitle.isEmpty ? "对话任务" : conversationTitle
            content.body = "请求执行「\(toolDisplayName)」，请点击前往确认"
            // Sound is played directly via NSSound with user-selected sound & volume to avoid double chime.
            content.userInfo = [
                "conversation_id": conversationID,
                "conversation_type": conversationType
            ]
            let reqID: String
            if let approvalID, !approvalID.isEmpty {
                reqID = "thinktank.approval.\(approvalID)"
            } else {
                reqID = "thinktank.approval.\(notice.id.uuidString)"
            }
            let req = UNNotificationRequest(
                identifier: reqID,
                content: content,
                trigger: nil
            )
            UNUserNotificationCenter.current().add(req) { _ in }
        }

        onApprovalVisualFallback?(notice)
    }

    func dismissApprovalNotification(approvalID: String) {
        guard isRunningInAppBundle, !approvalID.isEmpty else { return }
        let identifier = "thinktank.approval.\(approvalID)"
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [identifier])
        center.removeDeliveredNotifications(withIdentifiers: [identifier])
    }

    func clearHistory() {
        recentCompletions.removeAll()
    }

    private func persistPreferences() {
        if let data = try? JSONEncoder().encode(preferences) {
            UserDefaults.standard.set(data, forKey: Self.preferencesStorageKey)
        }
    }
}

extension TaskNotificationService: UNUserNotificationCenterDelegate {
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        // Show system banner & Notification Center entry even when ThinkTank is in the foreground.
        completionHandler([.banner, .list])
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let userInfo = response.notification.request.content.userInfo
        let convID = userInfo["conversation_id"] as? String ?? ""
        let convType = userInfo["conversation_type"] as? String ?? "direct"
        Task { @MainActor [weak self] in
            NSApp.activate(ignoringOtherApps: true)
            for window in NSApp.windows where window.canBecomeMain {
                window.deminiaturize(nil)
                window.makeKeyAndOrderFront(nil)
                break
            }
            if !convID.isEmpty {
                self?.onOpenConversation?(convID, convType)
            }
        }
        completionHandler()
    }
}
