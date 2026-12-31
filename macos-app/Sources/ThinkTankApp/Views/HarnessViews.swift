import AppKit
import SwiftUI
import ThinkTankLinkCore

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
    var workingDir: String? = nil
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "hand.raised.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.orange)
                    .accessibilityHidden(true)
                Text(items.count == 1 ? "待批准操作" : "待批准操作（\(items.count)）")
                    .font(.caption.weight(.semibold))
                Text("确认后才会继续执行")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer()
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(items) { item in
                        PendingApprovalRowView(
                            item: item,
                            isResolving: resolvingApprovalIDs.contains(item.approvalID),
                            workingDir: workingDir,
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
    @Published var activeDecision: String? = nil
}

private struct PendingApprovalRowView: View {
    let item: PendingApprovalItem
    let isResolving: Bool
    var workingDir: String? = nil
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    @StateObject private var ui = PendingApprovalRowUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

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
                    .frame(width: 24, height: 24)
                    .background(Color.orange.opacity(0.16), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(item.event.displayName)
                            .font(.callout.weight(.semibold))
                        StatusPill(
                            text: AppLabels.harnessRiskLabel(item.event.riskLevel),
                            color: AppLabels.harnessRiskColor(item.event.riskLevel)
                        )
                        Text("#\(item.event.stepIndex)")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.tertiary)
                        if !item.agentName.isEmpty {
                            StatusPill(
                                text: item.agentName,
                                color: .secondary,
                                icon: item.agentAvatar.isEmpty ? "brain.head.profile" : item.agentAvatar
                            )
                        }
                    }

                    if !item.event.summary.isEmpty {
                        Text(MessageRenderCache.shared.linkifiedPlainText(for: item.event.summary, workingDir: workingDir))
                            .font(.system(size: 11.5, design: .monospaced))
                            .foregroundStyle(.primary)
                            .lineLimit(2)
                            .textSelection(.enabled)
                    }
                }

                Spacer(minLength: 6)

                if hasArguments {
                    Button {
                        withAnimation(AppTheme.Motion.state(reduceMotion: reduceMotion)) {
                            ui.showArguments.toggle()
                        }
                    } label: {
                        HStack(spacing: 4) {
                            Text(ui.showArguments ? "收起参数" : "查看参数")
                            Image(systemName: "chevron.down")
                                .font(.caption2.weight(.semibold))
                                .rotationEffect(.degrees(ui.showArguments ? 180 : 0))
                        }
                        .font(.caption)
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: .orange, horizontalPadding: 7, verticalPadding: 3))
                    .help(ui.showArguments ? "收起完整参数" : "展开查看完整参数")
                }
            }

            if let reason = item.event.error, !reason.isEmpty {
                Label(reason, systemImage: "exclamationmark.shield.fill")
                    .font(.caption)
                    .foregroundStyle(.orange)
            }

            if ui.showArguments && hasArguments {
                ScrollView {
                    Text(MessageRenderCache.shared.linkifiedPlainText(
                        for: AppTheme.prettyFormatJSON(item.event.argumentsJSON),
                        workingDir: workingDir
                    ))
                        .font(.system(size: 11.5, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 120)
                .padding(8)
                .background(AppTheme.codeSurface.opacity(0.9), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            }

            HStack(spacing: 8) {
                AsyncActionButton(
                    isLoading: isResolving && (ui.activeDecision == nil || ui.activeDecision == "approve"),
                    loadingTitle: "批准中…",
                    spinnerTint: .white,
                    isDisabled: isResolving
                ) {
                    ui.activeDecision = "approve"
                    onApprove(item.approvalID)
                } label: {
                    Label("批准执行", systemImage: "checkmark.circle.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, tint: .green, controlSize: .small))

                if item.event.riskLevel != "critical" {
                    AsyncActionButton(
                        isLoading: isResolving && ui.activeDecision == "approve_session",
                        loadingTitle: "提交中…",
                        spinnerTint: .accentColor,
                        isDisabled: isResolving
                    ) {
                        ui.activeDecision = "approve_session"
                        onApproveSession(item.approvalID)
                    } label: {
                        Label("本次会话自动允许", systemImage: "bolt.shield.fill")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }

                AsyncActionButton(
                    isLoading: isResolving && ui.activeDecision == "reject",
                    loadingTitle: "拒绝中…",
                    spinnerTint: .red,
                    isDisabled: isResolving
                ) {
                    ui.activeDecision = "reject"
                    onReject(item.approvalID)
                } label: {
                    Label("拒绝", systemImage: "xmark.circle")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .small))

                Spacer(minLength: 0)
            }
            .onChange(of: isResolving) { _, resolving in
                if !resolving {
                    ui.activeDecision = nil
                }
            }
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(Color.orange.opacity(0.55), lineWidth: 1.25)
        )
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

@MainActor
final class ToolEventCardUIState: ObservableObject {
    @Published var isExpanded: Bool = false
    @Published var showFullScreenshot: Bool = false
    @Published var activeDecision: String? = nil
}

struct ToolEventCardView: View {
    let event: HarnessToolEvent
    let isResolving: Bool
    var isParentMessageActive: Bool = true
    var showInlineApprovalActions: Bool = false
    var workingDir: String? = nil
    let onApprove: (String) -> Void
    let onApproveSession: (String) -> Void
    let onReject: (String) -> Void

    @StateObject private var ui = ToolEventCardUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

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
                Image(systemName: harnessToolIconName(for: event.toolName))
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(statusColor)
                    .frame(width: 24, height: 24)
                    .background(statusColor.opacity(0.14), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(event.displayName)
                            .font(.caption.weight(.semibold))
                        StatusPill(
                            text: AppLabels.harnessRiskLabel(event.riskLevel),
                            color: AppLabels.harnessRiskColor(event.riskLevel)
                        )
                        Text("#\(event.stepIndex)")
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.tertiary)
                    }
                    if !event.summary.isEmpty {
                        Text(MessageRenderCache.shared.linkifiedPlainText(for: event.summary, workingDir: workingDir))
                            .font(.system(size: 11.5, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(shouldShowDetails ? 4 : 1)
                    }
                }

                Spacer(minLength: 6)

                statusBadge

                Button {
                    withAnimation(AppTheme.Motion.state(reduceMotion: reduceMotion)) {
                        ui.isExpanded.toggle()
                    }
                } label: {
                    Image(systemName: "chevron.down")
                        .font(.caption.weight(.semibold))
                        .rotationEffect(.degrees(shouldShowDetails ? 180 : 0))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, size: 24))
                .accessibilityLabel(shouldShowDetails ? "收起工具执行详情" : "展开工具执行详情")
                .help(shouldShowDetails ? "收起详情" : "展开参数与输出")
            }

            if effectiveStatus == "awaiting_approval", let approvalID = event.approvalID {
                if showInlineApprovalActions {
                    VStack(alignment: .leading, spacing: 8) {
                        if let reason = event.error, !reason.isEmpty {
                            Label(reason, systemImage: "exclamationmark.shield.fill")
                                .font(.caption)
                                .foregroundStyle(.orange)
                        }

                        HStack(spacing: 8) {
                            AsyncActionButton(
                                isLoading: isResolving && (ui.activeDecision == nil || ui.activeDecision == "approve"),
                                loadingTitle: "批准中…",
                                spinnerTint: .white,
                                isDisabled: isResolving
                            ) {
                                ui.activeDecision = "approve"
                                onApprove(approvalID)
                            } label: {
                                Label("批准执行", systemImage: "checkmark.circle.fill")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, tint: .green, controlSize: .small))

                            if event.riskLevel != "critical" {
                                AsyncActionButton(
                                    isLoading: isResolving && ui.activeDecision == "approve_session",
                                    loadingTitle: "提交中…",
                                    spinnerTint: .accentColor,
                                    isDisabled: isResolving
                                ) {
                                    ui.activeDecision = "approve_session"
                                    onApproveSession(approvalID)
                                } label: {
                                    Label("本次会话自动允许", systemImage: "bolt.shield.fill")
                                }
                                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                            }

                            AsyncActionButton(
                                isLoading: isResolving && ui.activeDecision == "reject",
                                loadingTitle: "拒绝中…",
                                spinnerTint: .red,
                                isDisabled: isResolving
                            ) {
                                ui.activeDecision = "reject"
                                onReject(approvalID)
                            } label: {
                                Label("拒绝", systemImage: "xmark.circle")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .small))
                        }
                        .onChange(of: isResolving) { _, resolving in
                            if !resolving {
                                ui.activeDecision = nil
                            }
                        }
                    }
                    .padding(.top, 2)
                } else {
                    HStack(spacing: 5) {
                        Image(systemName: "arrow.down.circle.fill")
                            .font(.caption)
                        Text("待批准 · 请在下方输入框上方确认")
                            .font(.caption)
                    }
                    .foregroundStyle(.orange)
                }
            }

            if let attID = event.attachmentID, !attID.isEmpty {
                Button {
                    ui.showFullScreenshot = true
                } label: {
                    AttachmentImageView(
                        attachmentID: attID,
                        fallbackLabel: "加载截图中…",
                        maxWidth: 380,
                        maxHeight: 220,
                        cornerRadius: AppTheme.Radius.md,
                        contentMode: .fit
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                            .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
                    )
                }
                .buttonStyle(InteractiveCardButtonStyle(tint: .accentColor, cornerRadius: AppTheme.Radius.md, drawsChrome: false))
                .accessibilityLabel("查看完整屏幕截图")
                .help("点击查看大图")
                .sheet(isPresented: $ui.showFullScreenshot) {
                    VStack(spacing: 12) {
                        HStack {
                            Text("屏幕截图预览")
                                .font(.headline)
                            Spacer()
                            Button("关闭") { ui.showFullScreenshot = false }
                                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                                .keyboardShortcut(.cancelAction)
                        }
                        AttachmentImageView(
                            attachmentID: attID,
                            maxWidth: 920,
                            maxHeight: 620,
                            cornerRadius: AppTheme.Radius.sm,
                            contentMode: .fit
                        )
                        .frame(maxWidth: 920, maxHeight: 620)
                    }
                    .padding(16)
                }
            }

            if shouldShowDetails {
                VStack(alignment: .leading, spacing: 6) {
                    if !event.argumentsJSON.isEmpty && event.argumentsJSON != "{}" {
                        Text("参数")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        Text(MessageRenderCache.shared.linkifiedPlainText(
                            for: AppTheme.prettyFormatJSON(event.argumentsJSON),
                            workingDir: workingDir
                        ))
                            .font(.system(size: 11.5, design: .monospaced))
                            .textSelection(.enabled)
                            .padding(8)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(AppTheme.codeSurface.opacity(0.85), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    }

                    if let out = event.output, !out.isEmpty {
                        Text("执行输出")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        ScrollView {
                            Text(MessageRenderCache.shared.linkifiedPlainText(for: out, workingDir: workingDir))
                                .font(.system(size: 11.5, design: .monospaced))
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(maxHeight: 180)
                        .padding(8)
                        .background(AppTheme.codeSurface.opacity(0.85), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    } else if let err = event.error, !err.isEmpty, effectiveStatus != "awaiting_approval" {
                        Text(MessageRenderCache.shared.linkifiedPlainText(for: err, workingDir: workingDir))
                            .font(.caption)
                            .foregroundStyle(.red)
                    }
                }
            }
        }
        .padding(10)
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
        .background(cardBackground, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(cardBorderColor, lineWidth: effectiveStatus == "awaiting_approval" ? 1.5 : 0.85)
        )
    }

    @ViewBuilder
    private var statusBadge: some View {
        switch effectiveStatus {
        case "awaiting_approval":
            StatusPill(text: "待确认", color: .orange)
        case "running":
            HStack(spacing: 5) {
                RotatingArcSpinner(size: 11, lineWidth: 1.5, tint: .blue)
                Text("执行中")
                    .font(.caption)
                    .foregroundStyle(.blue)
            }
        case "completed":
            HStack(spacing: 4) {
                Image(systemName: "checkmark.circle.fill")
                    .font(.caption)
                    .foregroundStyle(.green)
                if let ms = event.durationMS, ms > 0 {
                    Text("\(ms)ms")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
            }
        case "rejected":
            Label("已拒绝", systemImage: "hand.raised.fill")
                .font(.caption)
                .foregroundStyle(.orange)
        case "blocked":
            Label("已拦截", systemImage: "shield.slash.fill")
                .font(.caption)
                .foregroundStyle(.red)
        case "canceled":
            Label("已取消", systemImage: "stop.circle")
                .font(.caption)
                .foregroundStyle(.secondary)
        case "timed_out":
            Label("超时暂停", systemImage: "clock.badge.exclamationmark")
                .font(.caption)
                .foregroundStyle(.orange)
        default:
            Label("失败", systemImage: "exclamationmark.triangle.fill")
                .font(.caption)
                .foregroundStyle(.red)
        }
    }

    private var statusColor: Color {
        AppLabels.harnessStatusColor(effectiveStatus)
    }

    private var cardBackground: Color {
        if effectiveStatus == "awaiting_approval" {
            return Color.orange.opacity(0.08)
        }
        if effectiveStatus == "blocked" || effectiveStatus == "failed" {
            return Color.red.opacity(0.06)
        }
        return AppTheme.subtleFill
    }

    private var cardBorderColor: Color {
        if effectiveStatus == "awaiting_approval" {
            return Color.orange.opacity(0.55)
        }
        if effectiveStatus == "blocked" || effectiveStatus == "failed" {
            return Color.red.opacity(0.35)
        }
        return AppTheme.subtleBorder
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
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Mac 本机操控中心（Harness）")
                        .font(.title3.bold())
                    Text("检查 macOS 系统权限、内置工具能力与本机操作审计记录")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                AsyncActionButton(
                    isLoading: vm.isLoadingHarnessInspector,
                    loadingTitle: "刷新中…",
                    spinnerTint: .accentColor
                ) {
                    refreshAll()
                } label: {
                    Label("刷新状态", systemImage: "arrow.clockwise")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                Button("关闭") {
                    vm.showHarnessInspector = false
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            Picker("", selection: $ui.selectedTab) {
                Text("系统权限与环境").tag(0)
                Text("操作审计日志 (\(vm.toolExecutions.count))").tag(1)
                Text("内置工具清单 (\(vm.harnessStatus?.tools.count ?? 0))").tag(2)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            if ui.selectedTab == 0 {
                permissionsTab
            } else if ui.selectedTab == 1 {
                auditLogTab
            } else {
                toolCatalogTab
            }
        }
        .padding(20)
        .frame(minWidth: 560, idealWidth: 660, maxWidth: 780, minHeight: 440, idealHeight: 520, maxHeight: 640)
        .onAppear {
            if let initialTab = vm.harnessInspectorInitialTab {
                ui.selectedTab = initialTab
                vm.harnessInspectorInitialTab = nil
            }
            refreshAll()
        }
        .onDisappear {
            vm.locatedToolExecutionID = nil
        }
    }

    private var permissionsTab: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                let sidecarAcc = vm.harnessStatus?.permissions.accessibility ?? false
                let sidecarScr = vm.harnessStatus?.permissions.screenRecording ?? false

                permissionRow(
                    title: "辅助功能（Accessibility）",
                    detail: "用于鼠标点击、移动、拖拽、滚轮与键盘快捷键模拟（桌面控制必需）",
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
                    .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                }

                HStack {
                    Spacer()
                    AsyncActionButton(
                        isLoading: vm.isCreatingMacOperator,
                        loadingTitle: "创建中…",
                        spinnerTint: .white
                    ) {
                        Task {
                            let ok = await vm.createMacOperatorPreset()
                            if ok {
                                vm.showHarnessInspector = false
                            }
                        }
                    } label: {
                        Label("一键创建「Mac 操作助手」Agent", systemImage: "wand.and.stars")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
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
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title).font(.subheadline.weight(.semibold))
                    StatusPill(
                        text: statusLabelOverride ?? (granted ? "已授权" : "未授权"),
                        color: granted ? .green : .orange
                    )
                }
                Text(detail)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer()

            if let onRequest, !granted {
                Button("请求授权", action: onRequest)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            }
            Button("系统设置", action: onOpenSettings)
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
        }
        .padding(12)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
    }

    private var auditLogTab: some View {
        Group {
            if vm.toolExecutions.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "doc.text.magnifyingglass")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("暂无本机操作记录")
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollViewReader { proxy in
                    List(vm.toolExecutions) { item in
                        auditLogRow(item: item, isLocated: vm.locatedToolExecutionID == item.id)
                    }
                    .listStyle(.inset)
                    .onAppear {
                        scrollToLocatedTool(proxy: proxy)
                    }
                    .onChange(of: vm.locatedToolExecutionID) { _, _ in
                        scrollToLocatedTool(proxy: proxy)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func auditLogRow(item: ToolExecutionModel, isLocated: Bool) -> some View {
        let rowBackground: Color = isLocated ? Color.accentColor.opacity(0.12) : Color.clear
        let rowBorder: Color = isLocated ? Color.accentColor.opacity(0.55) : Color.clear
        let listBackground: Color = isLocated ? Color.accentColor.opacity(0.08) : Color.clear
        VStack(alignment: .leading, spacing: 4) {
            auditLogHeaderRow(item: item, isLocated: isLocated)
            if !item.summary.isEmpty {
                Text(item.summary)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            if !item.argumentsJSON.isEmpty, item.argumentsJSON != "{}" {
                Text("参数：" + item.argumentsJSON)
                    .font(.system(size: 10.5, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(isLocated ? 4 : 1)
            }
            if isLocated, !item.output.isEmpty {
                Text("输出：" + item.output)
                    .font(.system(size: 10.5, design: .monospaced))
                    .foregroundStyle(.primary)
                    .lineLimit(8)
                    .textSelection(.enabled)
            }
            if let err = item.errorMessage, !err.isEmpty {
                Text(err)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 4)
        .padding(.horizontal, isLocated ? 6 : 0)
        .background(rowBackground, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                .strokeBorder(rowBorder, lineWidth: 1.2)
        )
        .listRowBackground(listBackground)
        .id(item.id)
    }

    @ViewBuilder
    private func auditLogHeaderRow(item: ToolExecutionModel, isLocated: Bool) -> some View {
        HStack(spacing: 6) {
            if isLocated {
                Image(systemName: "scope")
                    .font(.caption.weight(.bold))
                    .foregroundStyle(Color.accentColor)
                    .accessibilityLabel("当前定位的工具执行")
            }
            Text(item.toolName)
                .font(.callout.bold())
            StatusPill(text: AppLabels.harnessToolGroupLabel(item.toolGroup), color: .accentColor)
            StatusPill(
                text: AppLabels.harnessStatusLabel(item.status),
                color: AppLabels.harnessStatusColor(item.status)
            )
            Spacer()
            if item.durationMS > 0 {
                Text("\(item.durationMS)ms")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
        }
    }

    private var toolCatalogTab: some View {
        List(vm.harnessStatus?.tools ?? []) { tool in
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(tool.displayName)
                        .font(.subheadline.weight(.semibold))
                    Text(tool.name)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                    Spacer()
                    StatusPill(text: AppLabels.harnessToolGroupLabel(tool.group), color: .accentColor)
                    StatusPill(
                        text: AppLabels.harnessRiskLabel(tool.baseRisk),
                        color: AppLabels.harnessRiskColor(tool.baseRisk)
                    )
                }
                Text(tool.description)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(.vertical, 4)
        }
        .listStyle(.inset)
    }

    private func scrollToLocatedTool(proxy: ScrollViewProxy) {
        guard let located = vm.locatedToolExecutionID, !located.isEmpty else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) {
            withAnimation(.easeInOut(duration: 0.2)) {
                proxy.scrollTo(located, anchor: .center)
            }
        }
    }

    private func refreshAll() {
        ui.localAccessibility = MacPermissionHelper.hasAccessibilityPermission()
        ui.localScreenRecording = MacPermissionHelper.hasScreenRecordingPermission()
        Task { await vm.refreshHarnessInspector() }
    }
}
