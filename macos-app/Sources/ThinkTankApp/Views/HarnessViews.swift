import AppKit
import SwiftUI

struct PendingApprovalItem: Identifiable, Equatable {
    let approvalID: String
    let messageID: String
    let agentName: String
    let agentAvatar: String
    let event: HarnessToolEvent

    var id: String { approvalID }
}

struct PendingApprovalDockView: View {
    let items: [PendingApprovalItem]
    let resolvingApprovalIDs: Set<String>
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "hand.raised.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.orange)
                Text(items.count == 1 ? "待批准操作" : "待批准操作（\(items.count)）")
                    .font(.caption.weight(.semibold))
                Text("确认后才会继续执行")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                Spacer()
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(items) { item in
                        PendingApprovalRowView(
                            item: item,
                            isResolving: resolvingApprovalIDs.contains(item.approvalID),
                            onApprove: onApprove,
                            onApproveSession: onApproveSession,
                            onReject: onReject
                        )
                    }
                }
            }
            .frame(maxHeight: items.count > 1 ? 240 : 210)
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(Color.orange.opacity(0.06))
    }
}

@MainActor
private final class PendingApprovalRowUIState: ObservableObject {
    @Published var showArguments: Bool = false
}

private struct PendingApprovalRowView: View {
    let item: PendingApprovalItem
    let isResolving: Bool
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    @StateObject private var ui = PendingApprovalRowUIState()

    private var hasArguments: Bool {
        let trimmed = item.event.argumentsJSON.trimmingCharacters(in: .whitespacesAndNewlines)
        return !trimmed.isEmpty && trimmed != "{}"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: harnessToolIconName(for: item.event.toolName))
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.orange)
                    .frame(width: 22, height: 22)
                    .background(Color.orange.opacity(0.16))
                    .clipShape(RoundedRectangle(cornerRadius: 6))

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(item.event.displayName)
                            .font(.caption.weight(.semibold))
                        Text(harnessRiskLabel(for: item.event.riskLevel))
                            .font(.caption2)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(harnessRiskColor(for: item.event.riskLevel).opacity(0.15))
                            .foregroundStyle(harnessRiskColor(for: item.event.riskLevel))
                            .clipShape(Capsule())
                        Text("#\(item.event.stepIndex)")
                            .font(.caption2)
                            .foregroundStyle(.tertiary)
                        if !item.agentName.isEmpty {
                            HStack(spacing: 3) {
                                Image(systemName: item.agentAvatar.isEmpty ? "brain.head.profile" : item.agentAvatar)
                                    .font(.system(size: 9))
                                Text(item.agentName)
                                    .font(.caption2)
                            }
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.secondary.opacity(0.1))
                            .clipShape(Capsule())
                        }
                    }

                    if !item.event.summary.isEmpty {
                        Text(item.event.summary)
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.primary)
                            .lineLimit(2)
                            .textSelection(.enabled)
                    }
                }

                Spacer(minLength: 6)

                if hasArguments {
                    Button {
                        withAnimation(.easeInOut(duration: 0.15)) {
                            ui.showArguments.toggle()
                        }
                    } label: {
                        Label(ui.showArguments ? "收起参数" : "参数", systemImage: ui.showArguments ? "chevron.up" : "chevron.down")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .help(ui.showArguments ? "收起完整参数" : "展开查看完整参数")
                }
            }

            if let reason = item.event.error, !reason.isEmpty {
                Label(reason, systemImage: "exclamationmark.shield.fill")
                    .font(.caption2)
                    .foregroundStyle(.orange)
            }

            if ui.showArguments && hasArguments {
                ScrollView {
                    Text(prettyFormatJSON(item.event.argumentsJSON))
                        .font(.system(.caption2, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 110)
                .padding(7)
                .background(Color(nsColor: .textBackgroundColor).opacity(0.85))
                .clipShape(RoundedRectangle(cornerRadius: 6))
            }

            HStack(spacing: 8) {
                Button {
                    onApprove(item.approvalID)
                } label: {
                    Label("批准执行", systemImage: "checkmark.circle.fill")
                        .font(.caption.weight(.semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(.green)
                .controlSize(.small)
                .disabled(isResolving)

                if item.event.riskLevel != "critical" {
                    Button {
                        onApproveSession(item.approvalID)
                    } label: {
                        Label("本次会话自动允许", systemImage: "bolt.shield.fill")
                            .font(.caption)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(isResolving)
                }

                Button(role: .destructive) {
                    onReject(item.approvalID)
                } label: {
                    Label("拒绝", systemImage: "xmark.circle")
                        .font(.caption)
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(isResolving)

                if isResolving {
                    ProgressView().controlSize(.mini)
                }

                Spacer(minLength: 0)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(nsColor: .controlBackgroundColor))
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(Color.orange.opacity(0.55), lineWidth: 1.25)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }
}

private func harnessToolIconName(for toolName: String) -> String {
    switch toolName {
    case "list_a2a_agents": return "person.3.sequence.fill"
    case "get_a2a_agent_card": return "doc.text.magnifyingglass"
    case "delegate_a2a_task", "delegate_a2a_tasks_parallel": return "point.3.connected.trianglepath.dotted"
    case "run_staged_qa_plan": return "shield.lefthalf.filled"
    case "report_qa_finding": return "checkmark.seal.fill"
    case "a2a_conformance_check": return "antenna.radiowaves.left.and.right"
    case "run_shell": return "terminal.fill"
    case "read_file": return "doc.text.magnifyingglass"
    case "write_file", "edit_file": return "square.and.pencil"
    case "list_directory": return "folder.fill"
    case "search_files": return "magnifyingglass"
    case "take_screenshot": return "camera.viewfinder"
    case "list_windows": return "macwindow.on.rectangle"
    case "mouse_click", "mouse_move", "mouse_drag", "mouse_scroll": return "cursorarrow.click.2"
    case "keyboard_type", "key_press": return "keyboard.fill"
    case "open_application": return "app.badge.checkmark"
    case "run_applescript": return "applescript.fill"
    case "clipboard_get", "clipboard_set": return "doc.on.clipboard"
    case "send_notification": return "bell.badge.fill"
    default: return "laptopcomputer"
    }
}

private func harnessRiskLabel(for riskLevel: String) -> String {
    switch riskLevel {
    case "read": return "只读"
    case "write": return "写入"
    case "exec": return "命令"
    case "gui": return "GUI"
    case "critical": return "高危"
    default: return riskLevel
    }
}

private func harnessRiskColor(for riskLevel: String) -> Color {
    switch riskLevel {
    case "read": return .teal
    case "write": return .indigo
    case "exec": return .orange
    case "gui": return .purple
    case "critical": return .red
    default: return .secondary
    }
}

private func prettyFormatJSON(_ raw: String) -> String {
    guard let data = raw.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data),
          let pretty = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]),
          let str = String(data: pretty, encoding: .utf8) else {
        return raw
    }
    return str
}

@MainActor
final class ToolEventCardUIState: ObservableObject {
    @Published var isExpanded: Bool = false
    @Published var showFullScreenshot: Bool = false
}

struct ToolEventCardView: View {
    let event: HarnessToolEvent
    let isResolving: Bool
    var isParentMessageActive: Bool = true
    var showInlineApprovalActions: Bool = false
    let attachmentURLProvider: (String) -> URL?
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    @StateObject private var ui = ToolEventCardUIState()

    private var effectiveStatus: String {
        if event.status == "awaiting_approval" && !isParentMessageActive {
            return "canceled"
        }
        return event.status
    }

    private var shouldShowDetails: Bool {
        ui.isExpanded
            || (showInlineApprovalActions && effectiveStatus == "awaiting_approval")
            || effectiveStatus == "failed"
            || effectiveStatus == "blocked"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: toolIconName)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(statusColor)
                    .frame(width: 22, height: 22)
                    .background(statusColor.opacity(0.14))
                    .clipShape(RoundedRectangle(cornerRadius: 6))

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(event.displayName)
                            .font(.caption.weight(.semibold))
                        Text(riskLabel)
                            .font(.caption2)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(riskColor.opacity(0.15))
                            .foregroundStyle(riskColor)
                            .clipShape(Capsule())
                        Text("#\(event.stepIndex)")
                            .font(.caption2)
                            .foregroundStyle(.tertiary)
                    }
                    if !event.summary.isEmpty {
                        Text(event.summary)
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(shouldShowDetails ? 4 : 1)
                    }
                }

                Spacer(minLength: 6)

                statusBadge

                Button {
                    withAnimation(.easeInOut(duration: 0.15)) {
                        ui.isExpanded.toggle()
                    }
                } label: {
                    Image(systemName: shouldShowDetails ? "chevron.up" : "chevron.down")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(shouldShowDetails ? "收起工具执行详情" : "展开工具执行详情")
                .help(shouldShowDetails ? "收起详情" : "展开参数与输出")
            }

            // Human-in-the-loop approval bar (shown inline only if explicitly enabled; otherwise handled in dock above composer)
            if effectiveStatus == "awaiting_approval", let approvalID = event.approvalID {
                if showInlineApprovalActions {
                    VStack(alignment: .leading, spacing: 8) {
                        if let reason = event.error, !reason.isEmpty {
                            Label(reason, systemImage: "exclamationmark.shield.fill")
                                .font(.caption)
                                .foregroundStyle(.orange)
                        }

                        HStack(spacing: 8) {
                            Button {
                                onApprove(approvalID)
                            } label: {
                                Label("批准执行", systemImage: "checkmark.circle.fill")
                                    .font(.caption.weight(.semibold))
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(.green)
                            .controlSize(.small)
                            .disabled(isResolving)

                            if event.riskLevel != "critical" {
                                Button {
                                    onApproveSession(approvalID)
                                } label: {
                                    Label("本次会话自动允许", systemImage: "bolt.shield.fill")
                                        .font(.caption)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(.small)
                                .disabled(isResolving)
                            }

                            Button(role: .destructive) {
                                onReject(approvalID)
                            } label: {
                                Label("拒绝", systemImage: "xmark.circle")
                                    .font(.caption)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(isResolving)

                            if isResolving {
                                ProgressView().controlSize(.mini)
                            }
                        }
                    }
                    .padding(.top, 2)
                } else {
                    HStack(spacing: 5) {
                        Image(systemName: "arrow.down.circle.fill")
                            .font(.caption2)
                        Text("待批准 · 请在下方输入框上方确认")
                            .font(.caption2)
                    }
                    .foregroundStyle(.orange)
                }
            }

            // Inline screenshot preview when take_screenshot produces an attachment
            if let attID = event.attachmentID, !attID.isEmpty, let url = attachmentURLProvider(attID) {
                Button {
                    ui.showFullScreenshot = true
                } label: {
                    AsyncImage(url: url) { phase in
                        switch phase {
                        case .success(let image):
                            image
                                .resizable()
                                .scaledToFit()
                                .frame(maxWidth: 360, maxHeight: 210)
                                .clipShape(RoundedRectangle(cornerRadius: 8))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 8)
                                        .strokeBorder(Color.secondary.opacity(0.25), lineWidth: 1)
                                )
                        default:
                            Label("加载截图中…", systemImage: "camera.viewfinder")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .padding(8)
                        }
                    }
                }
                .buttonStyle(.plain)
                .help("点击查看大图")
                .sheet(isPresented: $ui.showFullScreenshot) {
                    VStack(spacing: 12) {
                        HStack {
                            Text("屏幕截图预览")
                                .font(.headline)
                            Spacer()
                            Button("关闭") { ui.showFullScreenshot = false }
                        }
                        AsyncImage(url: url) { phase in
                            if case .success(let img) = phase {
                                img.resizable().scaledToFit()
                            } else {
                                ProgressView()
                            }
                        }
                        .frame(maxWidth: 920, maxHeight: 620)
                    }
                    .padding(16)
                }
            }

            // Collapsible arguments & output block
            if shouldShowDetails {
                VStack(alignment: .leading, spacing: 6) {
                    if !event.argumentsJSON.isEmpty && event.argumentsJSON != "{}" {
                        Text("参数")
                            .font(.caption2.bold())
                            .foregroundStyle(.secondary)
                        Text(prettyJSON(event.argumentsJSON))
                            .font(.system(.caption2, design: .monospaced))
                            .textSelection(.enabled)
                            .padding(8)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(Color(nsColor: .textBackgroundColor).opacity(0.75))
                            .clipShape(RoundedRectangle(cornerRadius: 6))
                    }

                    if let out = event.output, !out.isEmpty {
                        Text("执行输出")
                            .font(.caption2.bold())
                            .foregroundStyle(.secondary)
                        ScrollView {
                            Text(out)
                                .font(.system(.caption2, design: .monospaced))
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(maxHeight: 160)
                        .padding(8)
                        .background(Color(nsColor: .textBackgroundColor).opacity(0.75))
                        .clipShape(RoundedRectangle(cornerRadius: 6))
                    } else if let err = event.error, !err.isEmpty, effectiveStatus != "awaiting_approval" {
                        Text(err)
                            .font(.caption2)
                            .foregroundStyle(.red)
                    }
                }
            }
        }
        .padding(10)
        .frame(maxWidth: 540, alignment: .leading)
        .background(cardBackground)
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(cardBorderColor, lineWidth: effectiveStatus == "awaiting_approval" ? 1.5 : 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    @ViewBuilder
    private var statusBadge: some View {
        switch effectiveStatus {
        case "awaiting_approval":
            Text("待确认")
                .font(.caption2.bold())
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(Color.orange.opacity(0.18))
                .foregroundStyle(.orange)
                .clipShape(Capsule())
        case "running":
            HStack(spacing: 4) {
                ProgressView().controlSize(.mini)
                Text("执行中")
                    .font(.caption2)
                    .foregroundStyle(.blue)
            }
        case "completed":
            HStack(spacing: 3) {
                Image(systemName: "checkmark.circle.fill")
                    .font(.caption2)
                    .foregroundStyle(.green)
                if let ms = event.durationMS, ms > 0 {
                    Text("\(ms)ms")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
            }
        case "rejected":
            Label("已拒绝", systemImage: "hand.raised.fill")
                .font(.caption2)
                .foregroundStyle(.orange)
        case "blocked":
            Label("已拦截", systemImage: "shield.slash.fill")
                .font(.caption2)
                .foregroundStyle(.red)
        case "canceled":
            Label("已取消", systemImage: "stop.circle")
                .font(.caption2)
                .foregroundStyle(.secondary)
        default:
            Label("失败", systemImage: "exclamationmark.triangle.fill")
                .font(.caption2)
                .foregroundStyle(.red)
        }
    }

    private var toolIconName: String {
        harnessToolIconName(for: event.toolName)
    }

    private var riskLabel: String {
        harnessRiskLabel(for: event.riskLevel)
    }

    private var riskColor: Color {
        harnessRiskColor(for: event.riskLevel)
    }

    private var statusColor: Color {
        switch effectiveStatus {
        case "awaiting_approval": return .orange
        case "running": return .blue
        case "completed": return .green
        case "rejected": return .orange
        case "blocked", "failed": return .red
        default: return .secondary
        }
    }

    private var cardBackground: Color {
        if effectiveStatus == "awaiting_approval" {
            return Color.orange.opacity(0.08)
        }
        if effectiveStatus == "blocked" || effectiveStatus == "failed" {
            return Color.red.opacity(0.06)
        }
        return Color.secondary.opacity(0.07)
    }

    private var cardBorderColor: Color {
        if effectiveStatus == "awaiting_approval" {
            return Color.orange.opacity(0.55)
        }
        if effectiveStatus == "blocked" || effectiveStatus == "failed" {
            return Color.red.opacity(0.35)
        }
        return Color.secondary.opacity(0.2)
    }

    private func prettyJSON(_ raw: String) -> String {
        prettyFormatJSON(raw)
    }
}

@MainActor
final class HarnessInspectorUIState: ObservableObject {
    @Published var localAccessibility: Bool = MacPermissionHelper.hasAccessibilityPermission()
    @Published var localScreenRecording: Bool = MacPermissionHelper.hasScreenRecordingPermission()
    @Published var selectedTab: Int = 0
}

struct HarnessInspectorView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = HarnessInspectorUIState()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Image(systemName: "laptopcomputer.and.arrow.down")
                    .font(.title2)
                    .foregroundStyle(.tint)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Mac Harness 本机操控中心")
                        .font(.title3.bold())
                    Text("检查 macOS 系统权限、内置工具能力与本机操作审计记录")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button {
                    refreshAll()
                } label: {
                    Label("刷新状态", systemImage: "arrow.clockwise")
                }
                Button("关闭") {
                    vm.showHarnessInspector = false
                }
            }

            Picker("", selection: $ui.selectedTab) {
                Text("系统权限与环境").tag(0)
                Text("操作审计日志 (\(vm.toolExecutions.count))").tag(1)
                Text("内置工具清单 (\(vm.harnessStatus?.tools.count ?? 0))").tag(2)
            }
            .pickerStyle(.segmented)

            if ui.selectedTab == 0 {
                permissionsTab
            } else if ui.selectedTab == 1 {
                auditLogTab
            } else {
                toolCatalogTab
            }
        }
        .padding(20)
        .frame(minWidth: 540, idealWidth: 640, maxWidth: 760, minHeight: 420, idealHeight: 490, maxHeight: 620)
        .onAppear {
            refreshAll()
        }
    }

    private var permissionsTab: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                let sidecarAcc = vm.harnessStatus?.permissions.accessibility ?? false
                let sidecarScr = vm.harnessStatus?.permissions.screenRecording ?? false

                permissionRow(
                    title: "辅助功能（Accessibility）",
                    detail: "用于鼠标点击、移动、拖拽、滚轮与键盘快捷键模拟（GUI 控制必需）",
                    granted: ui.localAccessibility || sidecarAcc,
                    onRequest: {
                        MacPermissionHelper.requestAccessibilityPrompt()
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) { refreshAll() }
                    },
                    onOpenSettings: { MacPermissionHelper.openAccessibilitySettings() }
                )

                permissionRow(
                    title: "录屏与系统录音（Screen Recording）",
                    detail: "用于截取屏幕画面和读取其他应用窗口标题（截屏视觉控制必需）",
                    granted: ui.localScreenRecording || sidecarScr,
                    onRequest: {
                        MacPermissionHelper.requestScreenRecordingPrompt()
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) { refreshAll() }
                    },
                    onOpenSettings: { MacPermissionHelper.openScreenRecordingSettings() }
                )

                permissionRow(
                    title: "自动化（Automation / AppleEvents）",
                    detail: "用于通过 AppleScript 操控 Finder、Safari、备忘录、日历等 macOS 应用（首次执行时系统自动弹窗授权）",
                    granted: true,
                    statusLabelOverride: "按应用动态授权",
                    onRequest: nil,
                    onOpenSettings: { MacPermissionHelper.openAutomationSettings() }
                )

                Divider()

                if let st = vm.harnessStatus {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("本机运行环境")
                            .font(.subheadline.bold())
                        LabeledContent("平台", value: st.permissions.platform)
                        LabeledContent("默认工作目录", value: st.defaultWorkingDir)
                        LabeledContent(
                            "主屏逻辑坐标",
                            value: "\(st.permissions.screenWidth) × \(st.permissions.screenHeight)（缩放 \(String(format: "%.1f", st.permissions.scaleFactor))x）"
                        )
                    }
                    .font(.caption)
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.secondary.opacity(0.08))
                    .clipShape(RoundedRectangle(cornerRadius: 10))
                }

                HStack {
                    Spacer()
                    Button {
                        Task {
                            await vm.createMacOperatorPreset()
                            vm.showHarnessInspector = false
                        }
                    } label: {
                        Label("一键创建「Mac 操作助手」Agent", systemImage: "wand.and.stars")
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
        }
    }

    private func permissionRow(
        title: String,
        detail: String,
        granted: Bool,
        statusLabelOverride: String? = nil,
        onRequest: (() -> Void)?,
        onOpenSettings: @escaping () -> Void
    ) -> some View {
        HStack(alignment: .center, spacing: 12) {
            Image(systemName: granted ? "checkmark.shield.fill" : "exclamationmark.shield.fill")
                .font(.title2)
                .foregroundStyle(granted ? .green : .orange)

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title).font(.subheadline.weight(.semibold))
                    Text(statusLabelOverride ?? (granted ? "已授权" : "未授权"))
                        .font(.caption2.bold())
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background((granted ? Color.green : Color.orange).opacity(0.16))
                        .foregroundStyle(granted ? .green : .orange)
                        .clipShape(Capsule())
                }
                Text(detail)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer()

            if let onRequest, !granted {
                Button("请求授权", action: onRequest)
                    .controlSize(.small)
            }
            Button("系统设置", action: onOpenSettings)
                .controlSize(.small)
        }
        .padding(12)
        .background(Color.secondary.opacity(0.07))
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private var auditLogTab: some View {
        Group {
            if vm.toolExecutions.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "doc.text.magnifyingglass")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("暂无本机操作记录")
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List(vm.toolExecutions) { item in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            Text(item.toolName)
                                .font(.caption.bold())
                            Text(item.toolGroup)
                                .font(.caption2)
                                .padding(.horizontal, 5)
                                .padding(.vertical, 1)
                                .background(Color.accentColor.opacity(0.14))
                                .clipShape(Capsule())
                            Text(item.status)
                                .font(.caption2)
                                .foregroundStyle(item.status == "completed" ? .green : (item.status == "failed" || item.status == "blocked" ? .red : .orange))
                            Spacer()
                            if item.durationMS > 0 {
                                Text("\(item.durationMS)ms")
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        if !item.summary.isEmpty {
                            Text(item.summary)
                                .font(.system(.caption2, design: .monospaced))
                                .foregroundStyle(.secondary)
                                .lineLimit(2)
                        }
                        if let err = item.errorMessage, !err.isEmpty {
                            Text(err)
                                .font(.caption2)
                                .foregroundStyle(.red)
                                .lineLimit(2)
                        }
                    }
                    .padding(.vertical, 4)
                }
                .listStyle(.inset)
            }
        }
    }

    private var toolCatalogTab: some View {
        List(vm.harnessStatus?.tools ?? []) { tool in
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(tool.displayName)
                        .font(.subheadline.weight(.semibold))
                    Text(tool.name)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                    Spacer()
                    Text(tool.group)
                        .font(.caption2)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.accentColor.opacity(0.12))
                        .clipShape(Capsule())
                    Text(tool.baseRisk)
                        .font(.caption2)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.secondary.opacity(0.14))
                        .clipShape(Capsule())
                }
                Text(tool.description)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(.vertical, 3)
        }
        .listStyle(.inset)
    }

    private func refreshAll() {
        ui.localAccessibility = MacPermissionHelper.hasAccessibilityPermission()
        ui.localScreenRecording = MacPermissionHelper.hasScreenRecordingPermission()
        Task { await vm.refreshHarnessInspector() }
    }
}
