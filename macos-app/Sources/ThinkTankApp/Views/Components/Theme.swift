import AppKit
import SwiftUI

// MARK: - Unified Design Tokens

enum AppTheme {
    enum Radius {
        static let xs: CGFloat = 4
        static let sm: CGFloat = 6
        static let md: CGFloat = 8
        static let lg: CGFloat = 10
        static let xl: CGFloat = 12
        static let code: CGFloat = 10
        static let card: CGFloat = 14
    }

    enum Spacing {
        static let xs: CGFloat = 4
        static let sm: CGFloat = 8
        static let md: CGFloat = 12
        static let lg: CGFloat = 16
        static let xl: CGFloat = 20
    }

    enum Layout {
        /// Optimal reading measure (~40-44 CJK chars / ~68-74 Latin chars at 14pt).
        static let bubbleMaxWidth: CGFloat = 668
        static let userBubbleMaxWidth: CGFloat = 560
        static let cardMaxWidth: CGFloat = 640
    }

    /// Adaptive light/dark semantic surface tokens designed to prevent gray-on-gray muddiness
    /// and preserve a physical elevation hierarchy: Canvas -> Elevated Card -> Recessed Well.
    enum Surface {
        /// Crisp elevated paper card used for group chat replies.
        static let assistantCard = AppTheme.dynamicColor(
            light: (1.000, 1.000, 1.000, 0.98),
            dark:  (0.145, 0.153, 0.173, 0.96)
        )
        /// High-legibility translucent card tint layered over `.regularMaterial` on image/aurora wallpapers.
        static let assistantCardFrostedTint = AppTheme.dynamicColor(
            light: (1.000, 1.000, 1.000, 0.72),
            dark:  (0.105, 0.114, 0.133, 0.66)
        )
        /// Compact soft-tinted user message bubble (honors macOS System Accent Color in Light & Dark Mode).
        static let userBubble = Color(nsColor: NSColor(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            return NSColor.controlAccentColor.withAlphaComponent(isDark ? 0.21 : 0.105)
        })
        /// Recessed neutral well for code blocks and tables (reads recessed on both open canvas & paper cards).
        static let codeWell = AppTheme.dynamicColor(
            light: (0.955, 0.960, 0.970, 1.0),
            dark:  (0.082, 0.090, 0.108, 1.0)
        )
        /// Quiet header strip for code blocks and table headers.
        static let codeHeader = AppTheme.dynamicColor(
            light: (0.922, 0.932, 0.946, 1.0),
            dark:  (0.112, 0.123, 0.147, 1.0)
        )
        /// Subtle pill tint for inline backtick code spans.
        static let inlineCodeBg = AppTheme.dynamicColor(
            light: (0.080, 0.120, 0.200, 0.068),
            dark:  (1.000, 1.000, 1.000, 0.105)
        )
        /// Crisp high-contrast ink for inline code spans.
        static let inlineCodeFg = AppTheme.dynamicColor(
            light: (0.145, 0.215, 0.340, 1.0),
            dark:  (0.790, 0.855, 0.950, 1.0)
        )
        /// Subtle chrome for floating/hovered message action bar.
        static let actionBar = AppTheme.dynamicColor(
            light: (0.985, 0.988, 0.992, 0.92),
            dark:  (0.155, 0.165, 0.188, 0.92)
        )
    }

    enum Border {
        static let hairline = AppTheme.dynamicColor(
            light: (0.000, 0.000, 0.000, 0.085),
            dark:  (1.000, 1.000, 1.000, 0.105)
        )
        static let codeWell = AppTheme.dynamicColor(
            light: (0.050, 0.080, 0.140, 0.085),
            dark:  (1.000, 1.000, 1.000, 0.090)
        )
        static let cardShadow = AppTheme.dynamicColor(
            light: (0.040, 0.060, 0.120, 0.048),
            dark:  (0.000, 0.000, 0.000, 0.260)
        )
    }

    /// WCAG AA (>= 4.5:1) syntax & diagnostic-log palette calibrated for `Surface.codeWell`.
    enum Syntax {
        static let plain = AppTheme.dynamicColor(
            light: (0.118, 0.141, 0.188, 1.0),
            dark:  (0.898, 0.914, 0.941, 1.0)
        )
        static let keyword = AppTheme.dynamicColor(
            light: (0.427, 0.157, 0.851, 1.0),
            dark:  (0.769, 0.710, 0.992, 1.0)
        )
        static let string = AppTheme.dynamicColor(
            light: (0.059, 0.463, 0.431, 1.0),
            dark:  (0.369, 0.918, 0.831, 1.0)
        )
        static let comment = AppTheme.dynamicColor(
            light: (0.392, 0.455, 0.545, 1.0),
            dark:  (0.545, 0.584, 0.647, 1.0)
        )
        static let number = AppTheme.dynamicColor(
            light: (0.706, 0.325, 0.035, 1.0),
            dark:  (0.988, 0.827, 0.302, 1.0)
        )
        static let identifier = AppTheme.dynamicColor(
            light: (0.114, 0.306, 0.847, 1.0),
            dark:  (0.576, 0.773, 0.992, 1.0)
        )
    }

    /// WCAG AA (>= 4.5:1) link colors calibrated for canvas/prose, inline code capsules and fenced code wells.
    enum Link {
        /// Prose, tables, summaries and tool output links.
        static let prose = AppTheme.dynamicColor(
            light: (0.000, 0.322, 0.702, 1.0),
            dark:  (0.451, 0.761, 1.000, 1.0)
        )
        /// Links inside inline backtick code capsules (against `Surface.inlineCodeBg`).
        static let inlineCode = AppTheme.dynamicColor(
            light: (0.000, 0.271, 0.620, 1.0),
            dark:  (0.560, 0.820, 1.000, 1.0)
        )
        /// Links inside fenced code wells (against `Surface.codeWell`).
        static let codeWell = AppTheme.dynamicColor(
            light: (0.000, 0.298, 0.659, 1.0),
            dark:  (0.502, 0.800, 1.000, 1.0)
        )
    }

    static func dynamicColor(
        light: (r: CGFloat, g: CGFloat, b: CGFloat, a: CGFloat),
        dark: (r: CGFloat, g: CGFloat, b: CGFloat, a: CGFloat)
    ) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            let c = isDark ? dark : light
            return NSColor(srgbRed: c.r, green: c.g, blue: c.b, alpha: c.a)
        })
    }

    static let subtleFill = Color.secondary.opacity(0.08)
    static let subtleBorder = Color.secondary.opacity(0.18)
    static let cardSurface = Color(nsColor: .controlBackgroundColor)
    static let codeSurface = Color(nsColor: .textBackgroundColor)

    /// Deterministic low-saturation identity hue for differentiating agents in multi-agent chats & sidebar.
    private static let agentPalette: [Color] = [
        Color(red: 0.22, green: 0.48, blue: 0.78), // Steel Blue
        Color(red: 0.14, green: 0.56, blue: 0.54), // Deep Teal
        Color(red: 0.36, green: 0.42, blue: 0.78), // Slate Indigo
        Color(red: 0.68, green: 0.43, blue: 0.18), // Warm Ochre
        Color(red: 0.20, green: 0.56, blue: 0.36), // Forest Jade
        Color(red: 0.64, green: 0.31, blue: 0.46), // Muted Plum
        Color(red: 0.26, green: 0.52, blue: 0.62), // Ocean Slate
        Color(red: 0.54, green: 0.46, blue: 0.24)  // Olive Bronze
    ]

    static func agentTint(for agentID: String?, isOrchestrator: Bool = false) -> Color {
        if isOrchestrator {
            return Color(red: 0.48, green: 0.32, blue: 0.76)
        }
        guard let agentID, !agentID.isEmpty else {
            return .accentColor
        }
        // Stable FNV-1a 32-bit hash (unlike Swift's randomized per-run Hasher)
        var hash: UInt32 = 2166136261
        for byte in agentID.utf8 {
            hash ^= UInt32(byte)
            hash = hash &* 16777619
        }
        return agentPalette[Int(hash) % agentPalette.count]
    }

    static func prettyFormatJSON(_ raw: String) -> String {
        guard let data = raw.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data),
              let pretty = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]),
              let str = String(data: pretty, encoding: .utf8) else {
            return raw
        }
        return str
    }
}

// MARK: - Localized Labels & Human-Readable Mappings

struct AvatarOption: Identifiable, Sendable {
    let symbol: String
    let label: String
    var id: String { symbol }
}

enum AppLabels {
    static let avatarOptions: [AvatarOption] = [
        AvatarOption(symbol: "brain.head.profile", label: "通用专家"),
        AvatarOption(symbol: "point.3.connected.trianglepath.dotted", label: "总控编排"),
        AvatarOption(symbol: "checkmark.seal.fill", label: "质量契约"),
        AvatarOption(symbol: "macwindow", label: "界面交互"),
        AvatarOption(symbol: "shield.lefthalf.filled", label: "安全治理"),
        AvatarOption(symbol: "speedometer", label: "性能压测"),
        AvatarOption(symbol: "arrow.triangle.branch", label: "变更分析"),
        AvatarOption(symbol: "antenna.radiowaves.left.and.right", label: "协议联调"),
        AvatarOption(symbol: "laptopcomputer", label: "本机助手"),
        AvatarOption(symbol: "terminal.fill", label: "终端脚本"),
        AvatarOption(symbol: "cpu", label: "系统内核"),
        AvatarOption(symbol: "briefcase.fill", label: "产品业务"),
        AvatarOption(symbol: "hammer.fill", label: "架构工程"),
        AvatarOption(symbol: "scale.3d", label: "评审裁决"),
        AvatarOption(symbol: "chart.line.uptrend.xyaxis", label: "数据分析"),
        AvatarOption(symbol: "clock.arrow.circlepath", label: "定时任务"),
        AvatarOption(symbol: "globe.asia.australia.fill", label: "远程服务")
    ]

    static func groupModeLabel(_ mode: String) -> String {
        switch mode {
        case "mention": return "@点名"
        case "moderator": return "主持人"
        case "round_robin": return "轮流辩论"
        default: return "广播"
        }
    }

    static func memoryScopeLabel(_ scope: String) -> String {
        switch scope {
        case "global": return "用户全局"
        case "agent": return "Agent 专属"
        case "group": return "群组共识"
        default: return scope
        }
    }

    static func memoryCategoryLabel(_ category: String) -> String {
        switch category {
        case "preference": return "偏好"
        case "fact": return "事实"
        case "decision": return "决策"
        case "experience": return "经验"
        default: return category
        }
    }

    static func harnessToolGroupLabel(_ group: String) -> String {
        switch group {
        case "shell": return "终端命令"
        case "filesystem": return "文件读写"
        case "macos": return "系统控制"
        case "gui": return "桌面操控"
        case "a2a": return "A2A 编排"
        case "qa": return "QA 核验"
        case "maintenance": return "沙箱维护"
        case "skills": return "全局技能"
        default: return group
        }
    }

    static func harnessRiskLabel(_ riskLevel: String) -> String {
        switch riskLevel {
        case "read": return "只读"
        case "write": return "写入"
        case "exec": return "命令"
        case "gui": return "桌面"
        case "critical": return "高危"
        default: return riskLevel
        }
    }

    static func harnessRiskColor(_ riskLevel: String) -> Color {
        switch riskLevel {
        case "read": return .teal
        case "write": return .indigo
        case "exec": return .orange
        case "gui": return .purple
        case "critical": return .red
        default: return .secondary
        }
    }

    static func harnessStatusLabel(_ status: String) -> String {
        switch status {
        case "awaiting_approval": return "待确认"
        case "running": return "执行中"
        case "completed": return "已完成"
        case "rejected": return "已拒绝"
        case "blocked": return "已拦截"
        case "canceled": return "已取消"
        case "timed_out": return "超时暂停"
        case "failed": return "失败"
        default: return status
        }
    }

    static func harnessStatusColor(_ status: String) -> Color {
        switch status {
        case "awaiting_approval": return .orange
        case "running": return .blue
        case "completed": return .green
        case "rejected", "timed_out": return .orange
        case "blocked", "failed": return .red
        default: return .secondary
        }
    }

    static func qaRunStatusLabel(_ status: String) -> String {
        switch status {
        case "running": return "运行中"
        case "completed": return "已完成"
        case "aborted_circuit_breaker": return "已熔断中止"
        case "blocked_scope": return "白名单拦截"
        case "canceled": return "已取消"
        case "timed_out": return "超时兜底"
        case "failed": return "执行失败"
        case "pending": return "等待中"
        default: return status
        }
    }

    static func qaRunStatusColor(_ status: String) -> Color {
        switch status {
        case "running": return .blue
        case "completed": return .green
        case "aborted_circuit_breaker", "blocked_scope", "failed": return .red
        default: return .orange
        }
    }

    static func qaStageStatusLabel(_ status: String) -> String {
        switch status {
        case "pending": return "待执行"
        case "running": return "执行中"
        case "completed": return "已完成"
        case "skipped_circuit_breaker": return "熔断跳过"
        case "aborted_circuit_breaker": return "熔断中止"
        case "blocked_scope": return "白名单拦截"
        case "canceled": return "已取消"
        case "timed_out": return "超时暂停"
        case "failed": return "失败"
        default: return status
        }
    }

    static func qaTaskStatusLabel(_ status: String) -> String {
        qaStageStatusLabel(status)
    }

    static func qaTaskStatusColor(_ status: String) -> Color {
        switch status {
        case "completed": return .green
        case "running": return .blue
        case "pending": return .secondary
        case "skipped_circuit_breaker", "canceled": return .orange
        default: return .red
        }
    }
}

// MARK: - Reusable Feedback & Status Chrome

struct AppToast: Identifiable, Equatable, Sendable {
    enum Style: Equatable, Sendable {
        case info
        case success
        case warning
        case error
    }

    let id: UUID
    let style: Style
    let message: String
    let undoTitle: String?

    init(id: UUID = UUID(), style: Style, message: String, undoTitle: String? = nil) {
        self.id = id
        self.style = style
        self.message = message
        self.undoTitle = undoTitle
    }
}

struct InlineErrorBanner: View {
    let message: String
    var onDismiss: (() -> Void)?

    var body: some View {
        HStack(alignment: .center, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.caption)
                .foregroundStyle(.red)
                .accessibilityHidden(true)

            Text(message)
                .font(.caption)
                .foregroundStyle(.primary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .textSelection(.enabled)

            if let onDismiss {
                Button {
                    onDismiss()
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption2.weight(.semibold))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, isDestructive: true))
                .accessibilityLabel("关闭错误提示")
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(Color.red.opacity(0.09), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(Color.red.opacity(0.32), lineWidth: 1)
        )
    }
}

struct GlobalToastOverlay: View {
    let toast: AppToast
    var onUndo: (() -> Void)?
    let onDismiss: () -> Void

    private var accentColor: Color {
        switch toast.style {
        case .info: return .accentColor
        case .success: return .green
        case .warning: return .orange
        case .error: return .red
        }
    }

    private var iconName: String {
        switch toast.style {
        case .info: return "info.circle.fill"
        case .success: return "checkmark.circle.fill"
        case .warning: return "hand.raised.fill"
        case .error: return "exclamationmark.triangle.fill"
        }
    }

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: iconName)
                .font(.callout)
                .foregroundStyle(accentColor)
                .accessibilityHidden(true)

            Text(toast.message)
                .font(.callout)
                .foregroundStyle(.primary)
                .lineLimit(2)

            if let undoTitle = toast.undoTitle, let onUndo {
                Button(undoTitle) {
                    onUndo()
                }
                .buttonStyle(InteractivePillButtonStyle(tint: accentColor, isEmphasized: true, horizontalPadding: 9, verticalPadding: 3))
                .font(.caption.weight(.medium))
            }

            Button {
                onDismiss()
            } label: {
                Image(systemName: "xmark")
                    .font(.caption.weight(.semibold))
            }
            .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary))
            .accessibilityLabel("关闭提示")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(accentColor.opacity(0.35), lineWidth: 1)
        )
        .shadow(color: Color.black.opacity(0.12), radius: 10, y: 4)
        .frame(maxWidth: 520)
    }
}

struct StatusPill: View {
    let text: String
    var color: Color = .secondary
    var icon: String? = nil

    var body: some View {
        HStack(spacing: 4) {
            if let icon {
                Image(systemName: icon)
                    .font(.system(size: 10, weight: .semibold))
            }
            Text(text)
                .font(.caption.weight(.medium))
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 2)
        .background(color.opacity(0.13), in: Capsule())
        .foregroundStyle(color)
    }
}

@MainActor
final class CopyFeedbackUIState: ObservableObject {
    @Published var copied: Bool = false

    func triggerCopy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        copied = true
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(1.5))
            self?.copied = false
        }
    }
}

// MARK: - VoiceOver Announcer

@MainActor
enum AccessibilityAnnouncer {
    static func announce(_ message: String) {
        guard !message.isEmpty else { return }
        let element: Any = NSApp.mainWindow ?? NSApp as Any
        NSAccessibility.post(
            element: element,
            notification: .announcementRequested,
            userInfo: [
                .announcement: message,
                .priority: NSAccessibilityPriorityLevel.high.rawValue
            ]
        )
    }
}

// MARK: - LLM Endpoint Connectivity Tester (Pure Frontend Probe)

struct ConnectionTestResult: Equatable, Sendable {
    let success: Bool
    let message: String
}

enum LLMConnectionTester {
    static func test(
        provider: String,
        baseURL: String,
        apiKey: String,
        hasStoredKey: Bool,
        model: String
    ) async -> ConnectionTestResult {
        if provider == "mock" {
            return ConnectionTestResult(success: true, message: "本地 Mock 模式已就绪，无需联网鉴权")
        }

        let trimmedBase = baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedBase.isEmpty else {
            return ConnectionTestResult(success: false, message: "请先填写 API Base URL")
        }
        guard let normalizedBase = URL(string: trimmedBase),
              let scheme = normalizedBase.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              normalizedBase.host != nil else {
            return ConnectionTestResult(success: false, message: "Base URL 格式无效，请填写以 http:// 或 https:// 开头的完整地址")
        }

        let trimmedKey = apiKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedKey.isEmpty && !hasStoredKey {
            return ConnectionTestResult(success: false, message: "请先输入 API Key 再测试连通性")
        }

        // Build lightweight models probe URL
        let cleanBase = trimmedBase.hasSuffix("/") ? String(trimmedBase.dropLast()) : trimmedBase
        let isGeminiNative = provider == "gemini" && !cleanBase.lowercased().contains("/openai")
        let probeURLString = cleanBase.hasSuffix("/models") ? cleanBase : "\(cleanBase)/models"
        guard let probeURL = URL(string: probeURLString) else {
            return ConnectionTestResult(success: false, message: "无法构造探测地址：\(probeURLString)")
        }

        var req = URLRequest(url: probeURL)
        req.httpMethod = "GET"
        req.timeoutInterval = 10
        if !trimmedKey.isEmpty {
            if isGeminiNative {
                req.setValue(trimmedKey, forHTTPHeaderField: "x-goog-api-key")
            } else {
                req.setValue("Bearer \(trimmedKey)", forHTTPHeaderField: "Authorization")
            }
        }

        let started = Date()
        do {
            let (_, response) = try await URLSession.shared.data(for: req)
            let elapsedMS = Int(Date().timeIntervalSince(started) * 1000)
            guard let http = response as? HTTPURLResponse else {
                return ConnectionTestResult(success: false, message: "服务端未返回有效 HTTP 响应")
            }

            if (200..<300).contains(http.statusCode) {
                let modelHint = model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : " · 模型 \(model)"
                return ConnectionTestResult(success: true, message: "连接成功（HTTP \(http.statusCode) · \(elapsedMS)ms\(modelHint)）")
            }

            if http.statusCode == 401 || http.statusCode == 403 {
                if trimmedKey.isEmpty && hasStoredKey {
                    return ConnectionTestResult(
                        success: true,
                        message: "接口网络可达（\(elapsedMS)ms）；后端已保存加密密钥，如需重新校验密钥请重新输入后测试"
                    )
                }
                return ConnectionTestResult(success: false, message: "鉴权失败（HTTP \(http.statusCode)）：请检查 API Key 是否有效或是否有权访问该端点")
            }

            if http.statusCode == 404 {
                return ConnectionTestResult(
                    success: true,
                    message: "服务器可达（\(elapsedMS)ms），该端点未开放 /models 列表接口，仍可保存后直接发起对话验证"
                )
            }

            return ConnectionTestResult(success: false, message: "端点返回 HTTP \(http.statusCode)（\(elapsedMS)ms），请核对 Base URL 与服务状态")
        } catch {
            return ConnectionTestResult(success: false, message: "无法连接到端点：\(error.localizedDescription)")
        }
    }
}
