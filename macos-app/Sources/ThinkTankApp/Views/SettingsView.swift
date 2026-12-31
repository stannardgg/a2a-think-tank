import AppKit
import SwiftUI

@MainActor
final class SettingsUIState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var isTestingConnection: Bool = false
    @Published var connectionResult: ConnectionTestResult?
    @Published var draftMaxContextTokens: Int = 300_000
    @Published var draftSummaryThreshold: Int = 160
    @Published var draftCharThreshold: Int = 500_000
    @Published var draftKeepRecentWindow: Int = 40
    @Published var draftAgentWaitTimeoutSec: Int = 7200
    @Published var isSavingContextPolicy: Bool = false

    // LLM model settings drafts (applied only on Save / Test so Cancel is side-effect free)
    @Published var draftLLMProvider: String = "deepseek"
    @Published var draftLLMBaseURL: String = ""
    @Published var draftLLMModel: String = ""
    @Published var draftLLMAPIKeyInput: String = ""
    @Published var hasSyncedModelDraft: Bool = false

    // Storage GC & cache cleanup drafts
    @Published var draftGCPolicy: StorageGCPolicyModel = .defaultPolicy
    @Published var hasSyncedGCPolicy: Bool = false
    @Published var cleanUnboundAttachments: Bool = true
    @Published var cleanDeletedConvAttachments: Bool = true
    @Published var cleanSandboxes: Bool = true
    @Published var cleanOrphanTempFiles: Bool = true
    @Published var showForceCleanConfirm: Bool = false
    @Published var showGlobalBackgroundSheet: Bool = false
}

struct SettingsView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @ObservedObject var notificationService: TaskNotificationService
    @ObservedObject var backgroundStore: ChatBackgroundStore
    var isStandaloneWindow: Bool = false
    @StateObject private var ui = SettingsUIState()

    init(vm: ThinkTankViewModel, isStandaloneWindow: Bool = false) {
        self._vm = ObservedObject(wrappedValue: vm)
        self._notificationService = ObservedObject(wrappedValue: vm.notificationService)
        self._backgroundStore = ObservedObject(wrappedValue: vm.backgroundStore)
        self.isStandaloneWindow = isStandaloneWindow
    }

    private var currentPreset: LLMProviderPreset? {
        LLMProviderPreset.find(ui.draftLLMProvider)
    }

    private var providerSelection: Binding<String> {
        Binding(
            get: { ui.draftLLMProvider },
            set: { newVal in
                guard ui.draftLLMProvider != newVal else { return }
                ui.draftLLMProvider = newVal
                ui.connectionResult = nil
                applyPreset(newVal)
            }
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text("全局设置")
                    .font(.title2.bold())
                Spacer()
                if !isStandaloneWindow {
                    Button("关闭") {
                        vm.showSettings = false
                        Task { await vm.loadSettings() }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .keyboardShortcut(.cancelAction)
                }
            }

            Picker("", selection: $ui.selectedTab) {
                Text("默认模型与 API").tag(0)
                Text("上下文窗口策略").tag(1)
                Text("缓存与清理").tag(2)
                Text("界面与通知").tag(3)
                Text("全局 Skills").tag(4)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            if ui.selectedTab == 0 {
                modelSettingsTab
            } else if ui.selectedTab == 1 {
                contextPolicyTab
            } else if ui.selectedTab == 2 {
                storageAndCacheTab
            } else if ui.selectedTab == 3 {
                appearanceAndNotificationTab
            } else {
                GlobalSkillsSettingsView(vm: vm)
            }
        }
        .padding(20)
        .frame(minWidth: 580, idealWidth: 660, maxWidth: 760)
        .onAppear {
            syncContextDrafts()
            notificationService.refreshAuthorizationStatus()
            if ui.selectedTab == 2 {
                Task { await refreshStorageGC(syncDraft: true) }
            } else if ui.selectedTab == 4 {
                Task { await vm.refreshGlobalSkills() }
            }
        }
        .onChange(of: ui.selectedTab) { _, newTab in
            if newTab == 2 {
                Task { await refreshStorageGC(syncDraft: !ui.hasSyncedGCPolicy) }
            } else if newTab == 3 {
                notificationService.refreshAuthorizationStatus()
            } else if newTab == 4 {
                Task { await vm.refreshGlobalSkills() }
            }
        }
        .sheet(isPresented: $ui.showGlobalBackgroundSheet) {
            ChatBackgroundPickerSheet(
                backgroundStore: backgroundStore,
                conversationID: nil,
                conversationTitle: nil
            ) {
                ui.showGlobalBackgroundSheet = false
            }
        }
        .confirmationDialog(
            "确认强制清空全部沙箱与未绑定附件？",
            isPresented: $ui.showForceCleanConfirm,
            titleVisibility: .visible
        ) {
            Button("确认强制清理", role: .destructive) {
                Task {
                    _ = await vm.runStorageGC(
                        request: StorageGCRunRequestModel(
                            cleanUnboundAttachments: ui.cleanUnboundAttachments,
                            cleanDeletedConversationAttachments: ui.cleanDeletedConvAttachments,
                            cleanSandboxes: ui.cleanSandboxes,
                            cleanOrphanTempFiles: ui.cleanOrphanTempFiles,
                            forceAll: true
                        )
                    )
                }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("将忽略保留天数限制，立即删除已勾选目标中的所有历史 QA 沙箱目录和未绑定附件。正在运行中的 QA 任务沙箱、正常对话消息及已绑定附件/活跃截图会自动保留。")
        }
    }

    private var modelSettingsTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            Form {
                Picker("模型供应商", selection: providerSelection) {
                    ForEach(LLMProviderPreset.all) { preset in
                        Text(preset.displayName).tag(preset.id)
                    }
                }

                if ui.draftLLMProvider == "mock" {
                    Text("当前为本地离线 Mock 模式，无需配置 Base URL 与 API Key，适合功能与界面流程体验。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else {
                    TextField("Base URL", text: $ui.draftLLMBaseURL)
                        .onChange(of: ui.draftLLMBaseURL) { _, _ in ui.connectionResult = nil }

                    TextField("默认模型名称", text: $ui.draftLLMModel)

                    if let models = currentPreset?.suggestedModels, !models.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                Text("常用模型:")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                ForEach(models, id: \.self) { model in
                                    Button(model) {
                                        ui.draftLLMModel = model
                                    }
                                    .buttonStyle(
                                        InteractivePillButtonStyle(
                                            tint: .accentColor,
                                            isEmphasized: ui.draftLLMModel == model,
                                            horizontalPadding: 8,
                                            verticalPadding: 3
                                        )
                                    )
                                    .font(.caption)
                                }
                            }
                        }
                    }

                    SecureField(
                        vm.hasAPIKey ? "已配置 API Key（留空保持不变）" : "请输入 API Key",
                        text: $ui.draftLLMAPIKeyInput
                    )
                    .onChange(of: ui.draftLLMAPIKeyInput) { _, _ in ui.connectionResult = nil }

                    if let hint = currentPreset?.hint {
                        Text(hint)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .formStyle(.grouped)

            if let res = ui.connectionResult {
                HStack(spacing: 8) {
                    Image(systemName: res.success ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                        .foregroundStyle(res.success ? .green : .red)
                        .accessibilityHidden(true)
                    Text(res.message)
                        .font(.caption)
                        .foregroundStyle(res.success ? Color.primary : Color.red)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(
                    (res.success ? Color.green : Color.red).opacity(0.08),
                    in: RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder((res.success ? Color.green : Color.red).opacity(0.30), lineWidth: 1)
                )
            }

            Text("此配置用于未单独指定 API 的 Agent 以及后台摘要/记忆提炼；每个托管 Agent 也可在「编辑 Agent」中独立配置自己的模型与密钥。")
                .font(.caption)
                .foregroundStyle(.secondary)

            HStack(spacing: 10) {
                AsyncActionButton(
                    isLoading: ui.isTestingConnection,
                    loadingTitle: "测试中…",
                    spinnerTint: .accentColor,
                    isDisabled: vm.isSavingSettings
                ) {
                    runConnectionTest()
                } label: {
                    Label("测试连接", systemImage: "network")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))

                Spacer()

                if !isStandaloneWindow {
                    Button("取消") {
                        vm.showSettings = false
                        Task { await vm.loadSettings() }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                    .disabled(vm.isSavingSettings)
                }

                AsyncActionButton(
                    isLoading: vm.isSavingSettings,
                    loadingTitle: "保存中…",
                    spinnerTint: .white
                ) {
                    commitModelDraftsToVM()
                    Task {
                        let saved = await vm.saveSettings(closeSheet: !isStandaloneWindow)
                        if !saved {
                            // Roll the drafts back to the persisted backend values on failure.
                            await vm.loadSettings()
                            syncModelDrafts()
                        }
                    }
                } label: {
                    Text("保存配置")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 88))
            }
        }
    }

    private var contextPolicyTab: some View {
        let presets: [(title: String, maxTokens: Int, msg: Int, chars: Int, keep: Int)] = [
            ("紧凑 64K", 64_000, 40, 200_000, 10),
            ("均衡 128K", 128_000, 80, 400_000, 20),
            ("标准 300K", 300_000, 160, 500_000, 40),
            ("超大 500K", 500_000, 300, 1_000_000, 60)
        ]

        let clampedKeep = min(ui.draftKeepRecentWindow, max(2, ui.draftSummaryThreshold - 1))
        let hasChanges = ui.draftMaxContextTokens != vm.contextMaxTokens ||
            ui.draftSummaryThreshold != vm.contextSummaryThreshold ||
            ui.draftCharThreshold != vm.contextCharThreshold ||
            clampedKeep != vm.contextKeepRecentWindow ||
            ui.draftAgentWaitTimeoutSec != vm.agentWaitTimeoutSec
        let timeoutPresets: [(title: String, sec: Int)] = [
            ("30 分钟", 1800),
            ("1 小时", 3600),
            ("2 小时（默认）", 7200),
            ("4 小时", 14400)
        ]

        return VStack(alignment: .leading, spacing: 14) {
            Form {
                Section("快速预设") {
                    HStack(spacing: 8) {
                        ForEach(presets, id: \.title) { p in
                            let isSelected = ui.draftMaxContextTokens == p.maxTokens &&
                                ui.draftSummaryThreshold == p.msg &&
                                ui.draftCharThreshold == p.chars &&
                                ui.draftKeepRecentWindow == p.keep
                            Button {
                                ui.draftMaxContextTokens = p.maxTokens
                                ui.draftSummaryThreshold = p.msg
                                ui.draftCharThreshold = p.chars
                                ui.draftKeepRecentWindow = p.keep
                            } label: {
                                Text(p.title)
                                    .font(.caption.weight(isSelected ? .semibold : .regular))
                                    .foregroundStyle(isSelected ? Color.accentColor : Color.primary)
                                    .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(
                                InteractivePillButtonStyle(
                                    tint: .accentColor,
                                    isEmphasized: isSelected,
                                    cornerRadius: AppTheme.Radius.sm,
                                    horizontalPadding: 8,
                                    verticalPadding: 5
                                )
                            )
                        }
                    }
                }

                Section("自动压缩阈值") {
                    Stepper(value: $ui.draftMaxContextTokens, in: 16_000...2_000_000, step: 16_000) {
                        HStack {
                            Text("上下文 Token 预算")
                            Spacer()
                            Text("\(ui.draftMaxContextTokens / 1000)k tok")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $ui.draftSummaryThreshold, in: 4...1000, step: 4) {
                        HStack {
                            Text("自动压缩消息条数阈值")
                            Spacer()
                            Text("\(ui.draftSummaryThreshold) 条")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $ui.draftCharThreshold, in: 2000...2_000_000, step: 4000) {
                        HStack {
                            Text("自动压缩字符预算上限")
                            Spacer()
                            Text("\(ui.draftCharThreshold) 字")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $ui.draftKeepRecentWindow, in: 2...max(2, min(400, ui.draftSummaryThreshold - 1)), step: 2) {
                        HStack {
                            Text("压缩后保留最近消息")
                            Spacer()
                            Text("\(clampedKeep) 条")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                Section("Agent 默认等待时间与超时兜底") {
                    HStack(spacing: 8) {
                        ForEach(timeoutPresets, id: \.sec) { p in
                            let isSelected = ui.draftAgentWaitTimeoutSec == p.sec
                            Button {
                                ui.draftAgentWaitTimeoutSec = p.sec
                            } label: {
                                Text(p.title)
                                    .font(.caption.weight(isSelected ? .semibold : .regular))
                                    .foregroundStyle(isSelected ? Color.accentColor : Color.primary)
                                    .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(
                                InteractivePillButtonStyle(
                                    tint: .accentColor,
                                    isEmphasized: isSelected,
                                    cornerRadius: AppTheme.Radius.sm,
                                    horizontalPadding: 6,
                                    verticalPadding: 5
                                )
                            )
                        }
                    }

                    Stepper(value: $ui.draftAgentWaitTimeoutSec, in: 60...86400, step: 600) {
                        HStack {
                            Text("所有 Agent 默认等待上限")
                            Spacer()
                            Text(Self.formatAgentTimeout(ui.draftAgentWaitTimeoutSec))
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Text("所有 Agent 默认等待 2 小时（7200 秒）以防中途超时；若仍触发超时，系统自动兜底输出已处理结果并保存断点，输入「继续」即可恢复进度。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .formStyle(.grouped)

            Text("单聊或群聊的未压缩消息超过上述任一阈值时，系统会自动将较早的对话提炼为滚动摘要以节省 Token 并保持上下文连贯。")
                .font(.caption)
                .foregroundStyle(.secondary)

            HStack {
                Spacer()
                AsyncActionButton(
                    isLoading: ui.isSavingContextPolicy,
                    loadingTitle: "应用中…",
                    spinnerTint: .white,
                    isDisabled: !hasChanges
                ) {
                    ui.draftKeepRecentWindow = clampedKeep
                    ui.isSavingContextPolicy = true
                    Task {
                        _ = await vm.saveContextPolicy(
                            maxContextTokens: ui.draftMaxContextTokens,
                            summaryThreshold: ui.draftSummaryThreshold,
                            charThreshold: ui.draftCharThreshold,
                            keepRecentWindow: clampedKeep,
                            agentWaitTimeoutSec: ui.draftAgentWaitTimeoutSec
                        )
                        ui.isSavingContextPolicy = false
                    }
                } label: {
                    Text("应用上下文策略")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
            }
        }
    }

    // MARK: - Storage GC & Client Cache Tab

    private var storageAndCacheTab: some View {
        let presets: [(title: String, interval: Int, unboundHrs: Int, sandboxDays: Int)] = [
            ("严格", 30, 6, 3),
            ("均衡", 60, 24, 7),
            ("宽松", 360, 72, 30)
        ]

        let baseIntervalOptions = [15, 30, 60, 180, 360, 720, 1440]
        let intervalOptions: [Int] = baseIntervalOptions.contains(ui.draftGCPolicy.intervalMinutes)
            ? baseIntervalOptions
            : (baseIntervalOptions + [ui.draftGCPolicy.intervalMinutes]).sorted()

        let hasPolicyChanges = ui.draftGCPolicy != vm.storageGCPolicy
        let hasAnyManualTarget = ui.cleanUnboundAttachments || ui.cleanDeletedConvAttachments || ui.cleanSandboxes || ui.cleanOrphanTempFiles

        return VStack(alignment: .leading, spacing: 12) {
            ScrollView {
                Form {
                    Section {
                        if let status = vm.storageGCStatus {
                            let usage = status.usage

                            HStack {
                                Label("后端数据总占用", systemImage: "internaldrive")
                                    .font(.callout.weight(.medium))
                                Spacer()
                                Text(Self.formatBytes(usage.totalManagedBytes))
                                    .font(.callout.bold().monospacedDigit())
                            }

                            storageBreakdownRow(
                                title: "QA 专家沙箱 (qa_sandboxes)",
                                subtitle: "\(usage.sandboxDirCount) 个运行目录",
                                bytes: usage.sandboxesBytes
                            )

                            storageBreakdownRow(
                                title: "附件与截图 (attachments)",
                                subtitle: attachmentUsageSubtitle(usage),
                                bytes: usage.attachmentsBytes
                            )

                            storageBreakdownRow(
                                title: "主数据库 (thinktank.db)",
                                subtitle: "对话、记忆与审计记录（持久数据）",
                                bytes: usage.databaseBytes
                            )

                            if let local = vm.localClientCacheStats {
                                storageBreakdownRow(
                                    title: "客户端对话缓存",
                                    subtitle: "\(local.diskFileCount) 个磁盘快照 · \(local.memoryConversationCount) 个内存会话",
                                    bytes: local.diskBytes
                                )
                            }

                            HStack(spacing: 8) {
                                Text(gcScheduleSummary(status))
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                Spacer()
                                if !usage.dataDir.isEmpty {
                                    Button("在 Finder 显示") {
                                        NSWorkspace.shared.open(URL(fileURLWithPath: usage.dataDir))
                                    }
                                    .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, defaultForeground: .accentColor, horizontalPadding: 6, verticalPadding: 2))
                                    .font(.caption)
                                }
                            }
                        } else if vm.isLoadingStorageGC {
                            HStack(spacing: 8) {
                                RotatingArcSpinner(size: 14, lineWidth: 1.8, tint: .accentColor)
                                Text("正在扫描本地存储占用…")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        } else {
                            Text("暂未获取到存储状态，点击刷新重试。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    } header: {
                        HStack {
                            Text("磁盘与缓存占用")
                            Spacer()
                            AsyncActionButton(
                                isLoading: vm.isLoadingStorageGC,
                                spinnerTint: .accentColor,
                                isDisabled: vm.isRunningStorageGC
                            ) {
                                Task { await refreshStorageGC(syncDraft: false) }
                            } label: {
                                Label("刷新", systemImage: "arrow.clockwise")
                                    .font(.caption)
                            }
                            .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 6, verticalPadding: 2))
                        }
                    }

                    Section("后端自动清理策略") {
                        Toggle("启用后台定时自动清理", isOn: $ui.draftGCPolicy.enabled)

                        HStack(spacing: 8) {
                            ForEach(presets, id: \.title) { p in
                                let isSelected = ui.draftGCPolicy.intervalMinutes == p.interval &&
                                    ui.draftGCPolicy.unboundAttachmentMaxAgeHours == p.unboundHrs &&
                                    ui.draftGCPolicy.sandboxMaxAgeDays == p.sandboxDays
                                Button {
                                    ui.draftGCPolicy.intervalMinutes = p.interval
                                    ui.draftGCPolicy.unboundAttachmentMaxAgeHours = p.unboundHrs
                                    ui.draftGCPolicy.sandboxMaxAgeDays = p.sandboxDays
                                } label: {
                                    Text("\(p.title) (\(p.unboundHrs)h/\(p.sandboxDays)天)")
                                        .font(.caption.weight(isSelected ? .semibold : .regular))
                                        .foregroundStyle(isSelected ? Color.accentColor : Color.primary)
                                        .frame(maxWidth: .infinity)
                                }
                                .buttonStyle(
                                    InteractivePillButtonStyle(
                                        tint: .accentColor,
                                        isEmphasized: isSelected,
                                        cornerRadius: AppTheme.Radius.sm,
                                        horizontalPadding: 6,
                                        verticalPadding: 5
                                    )
                                )
                            }
                        }

                        Picker("定时扫描间隔", selection: $ui.draftGCPolicy.intervalMinutes) {
                            ForEach(intervalOptions, id: \.self) { mins in
                                Text(Self.formatIntervalOption(mins)).tag(mins)
                            }
                        }
                        .disabled(!ui.draftGCPolicy.enabled)

                        Stepper(value: $ui.draftGCPolicy.unboundAttachmentMaxAgeHours, in: 1...720, step: 6) {
                            HStack {
                                Text("未绑定附件保留时长")
                                Spacer()
                                Text("\(ui.draftGCPolicy.unboundAttachmentMaxAgeHours) 小时")
                                    .font(.callout.monospacedDigit())
                                    .foregroundStyle(.secondary)
                            }
                        }

                        Stepper(value: $ui.draftGCPolicy.sandboxMaxAgeDays, in: 1...365, step: 1) {
                            HStack {
                                Text("QA 沙箱目录保留天数")
                                Spacer()
                                Text("\(ui.draftGCPolicy.sandboxMaxAgeDays) 天")
                                    .font(.callout.monospacedDigit())
                                    .foregroundStyle(.secondary)
                            }
                        }

                        Toggle("自动清理已删除会话的关联附件", isOn: $ui.draftGCPolicy.cleanDeletedConversationAttachments)
                        Toggle("自动清理上传临时残片与空目录", isOn: $ui.draftGCPolicy.cleanOrphanTempFiles)
                    }

                    Section("手动清理范围") {
                        Toggle("历史 QA 沙箱目录 (qa_sandboxes)", isOn: $ui.cleanSandboxes)
                        Toggle("未绑定消息的孤儿附件", isOn: $ui.cleanUnboundAttachments)
                        Toggle("已删除会话的关联附件", isOn: $ui.cleanDeletedConvAttachments)
                        Toggle("上传临时残片 (.upload-*) 与空目录", isOn: $ui.cleanOrphanTempFiles)
                    }

                    Section("定时 Agent：清理沙箱缓存") {
                        HStack(spacing: 10) {
                            Image(systemName: "clock.arrow.circlepath")
                                .foregroundStyle(.teal)
                            VStack(alignment: .leading, spacing: 2) {
                                if let task = vm.builtInSandboxCleanupTask {
                                    Text("\(task.name)（\(task.enabled ? task.scheduleDisplayLabel : "已暂停")）")
                                        .font(.callout.weight(.medium))
                                    Text(task.lastSummary ?? "按计划自动巡检并清理历史沙箱缓存，自动保护运行中的沙箱任务")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(2)
                                } else {
                                    Text("定时清理沙箱缓存 Agent")
                                        .font(.callout.weight(.medium))
                                    Text("可随时开启定时 Agent 定期自动巡检、清理沙箱缓存并输出报告。")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            Button("管理定时 Agent…") {
                                if !isStandaloneWindow {
                                    vm.showSettings = false
                                }
                                vm.openScheduledAgentsManager()
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                        }
                    }
                }
                .formStyle(.grouped)
            }
            .frame(minHeight: 360, maxHeight: 460)

            if let msg = vm.lastStorageGCMessage {
                HStack(spacing: 8) {
                    Image(systemName: vm.lastStorageGCIsError ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                        .foregroundStyle(vm.lastStorageGCIsError ? .red : .green)
                        .accessibilityHidden(true)
                    Text(msg)
                        .font(.caption)
                        .foregroundStyle(vm.lastStorageGCIsError ? Color.red : Color.primary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(
                    (vm.lastStorageGCIsError ? Color.red : Color.green).opacity(0.08),
                    in: RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder((vm.lastStorageGCIsError ? Color.red : Color.green).opacity(0.30), lineWidth: 1)
                )
            }

            HStack(spacing: 8) {
                Button {
                    Task { await vm.clearLocalClientCache() }
                } label: {
                    Label("清空客户端缓存", systemImage: "memorychip")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                .disabled(vm.isRunningStorageGC)

                Button(role: .destructive) {
                    ui.showForceCleanConfirm = true
                } label: {
                    Label("强制清空全部", systemImage: "trash")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary))
                .disabled(vm.isRunningStorageGC || !hasAnyManualTarget)

                Spacer()

                AsyncActionButton(
                    isLoading: vm.isRunningStorageGC,
                    loadingTitle: "清理中…",
                    spinnerTint: .accentColor,
                    isDisabled: !hasAnyManualTarget
                ) {
                    Task {
                        _ = await vm.runStorageGC(
                            request: StorageGCRunRequestModel(
                                cleanUnboundAttachments: ui.cleanUnboundAttachments,
                                cleanDeletedConversationAttachments: ui.cleanDeletedConvAttachments,
                                cleanSandboxes: ui.cleanSandboxes,
                                cleanOrphanTempFiles: ui.cleanOrphanTempFiles,
                                forceAll: false
                            )
                        )
                    }
                } label: {
                    Label("按策略清理", systemImage: "sparkles")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))

                AsyncActionButton(
                    isLoading: vm.isSavingStorageGCPolicy,
                    loadingTitle: "保存中…",
                    spinnerTint: .white,
                    isDisabled: !hasPolicyChanges
                ) {
                    Task {
                        if await vm.saveStorageGCPolicy(ui.draftGCPolicy) {
                            ui.draftGCPolicy = vm.storageGCPolicy
                            ui.hasSyncedGCPolicy = true
                        }
                    }
                } label: {
                    Text("保存策略")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 84))
            }
        }
    }

    @ViewBuilder
    private func storageBreakdownRow(title: String, subtitle: String, bytes: Int64) -> some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.callout)
                Text(subtitle)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer()
            Text(Self.formatBytes(bytes))
                .font(.callout.monospacedDigit())
                .foregroundStyle(.secondary)
        }
    }

    private func attachmentUsageSubtitle(_ usage: StorageUsageSummaryModel) -> String {
        var parts = ["\(usage.attachmentsFileCount) 个文件"]
        if usage.unboundAttachmentCount > 0 {
            parts.append("未绑定 \(usage.unboundAttachmentCount)")
        }
        if usage.deletedConvAttachmentCount > 0 {
            parts.append("已删会话 \(usage.deletedConvAttachmentCount)")
        }
        if usage.orphanTempFileCount > 0 {
            parts.append("临时残片 \(usage.orphanTempFileCount)")
        }
        return parts.joined(separator: " · ")
    }

    private func gcScheduleSummary(_ status: StorageGCStatusModel) -> String {
        var segments: [String] = []
        if let last = status.lastRun {
            let triggerLabel: String
            switch last.trigger {
            case "manual": triggerLabel = "手动"
            case "startup": triggerLabel = "启动"
            case "scheduled": triggerLabel = "定时"
            default: triggerLabel = "自动"
            }
            let timeStr = Self.formatTimestamp(last.ranAt)
            segments.append("上次清理(\(triggerLabel))：\(timeStr)，释放 \(Self.formatBytes(last.bytesFreed))")
        }
        if status.policy.enabled, let next = status.nextRunAt {
            segments.append("下次计划：\(Self.formatTimestamp(next))")
        } else if !status.policy.enabled {
            segments.append("定时清理已暂停")
        }
        return segments.isEmpty ? "尚未执行过清理任务" : segments.joined(separator: " · ")
    }

    private func refreshStorageGC(syncDraft: Bool) async {
        await vm.loadStorageGCStatus()
        if syncDraft {
            ui.draftGCPolicy = vm.storageGCPolicy
            ui.hasSyncedGCPolicy = true
        }
    }

    private static func formatBytes(_ bytes: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: max(0, bytes), countStyle: .file)
    }

    private static func formatIntervalOption(_ minutes: Int) -> String {
        if minutes >= 60 && minutes % 60 == 0 {
            return "每 \(minutes / 60) 小时"
        }
        return "每 \(minutes) 分钟"
    }

    private static func formatAgentTimeout(_ seconds: Int) -> String {
        if seconds >= 3600 && seconds % 3600 == 0 {
            return "\(seconds / 3600) 小时（\(seconds) 秒）"
        }
        if seconds >= 60 && seconds % 60 == 0 {
            let h = seconds / 3600
            let m = (seconds % 3600) / 60
            if h > 0 {
                return "\(h) 小时 \(m) 分钟"
            }
            return "\(m) 分钟（\(seconds) 秒）"
        }
        return "\(seconds) 秒"
    }

    private static func formatTimestamp(_ isoString: String) -> String {
        let isoFrac = ISO8601DateFormatter()
        isoFrac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]
        guard let date = isoFrac.date(from: isoString) ?? iso.date(from: isoString) else {
            return isoString
        }
        let f = DateFormatter()
        f.dateFormat = "MM-dd HH:mm"
        return f.string(from: date)
    }

    private func syncContextDrafts() {
        ui.draftMaxContextTokens = vm.contextMaxTokens
        ui.draftSummaryThreshold = vm.contextSummaryThreshold
        ui.draftCharThreshold = vm.contextCharThreshold
        ui.draftKeepRecentWindow = vm.contextKeepRecentWindow
        ui.draftAgentWaitTimeoutSec = vm.agentWaitTimeoutSec
        syncModelDrafts()
    }

    private func syncModelDrafts() {
        ui.draftLLMProvider = vm.llmProvider
        ui.draftLLMBaseURL = vm.llmBaseURL
        ui.draftLLMModel = vm.llmModel
        ui.draftLLMAPIKeyInput = vm.llmAPIKeyInput
        ui.hasSyncedModelDraft = true
    }

    private func commitModelDraftsToVM() {
        vm.llmProvider = ui.draftLLMProvider
        vm.llmBaseURL = ui.draftLLMBaseURL
        vm.llmModel = ui.draftLLMModel
        vm.llmAPIKeyInput = ui.draftLLMAPIKeyInput
    }

    private func applyPreset(_ provider: String) {
        if provider == "mock" {
            ui.draftLLMBaseURL = ""
            ui.draftLLMModel = ""
            return
        }
        guard let preset = LLMProviderPreset.find(provider),
              !preset.defaultBaseURL.isEmpty else {
            return
        }
        ui.draftLLMBaseURL = preset.defaultBaseURL
        ui.draftLLMModel = preset.defaultModel
    }

    private func runConnectionTest() {
        ui.isTestingConnection = true
        ui.connectionResult = nil
        let provider = ui.draftLLMProvider
        let baseURL = ui.draftLLMBaseURL
        let apiKey = ui.draftLLMAPIKeyInput
        let hasStored = vm.hasAPIKey && ui.draftLLMProvider == vm.llmProvider
        let model = ui.draftLLMModel
        Task {
            let result = await LLMConnectionTester.test(
                provider: provider,
                baseURL: baseURL,
                apiKey: apiKey,
                hasStoredKey: hasStored,
                model: model
            )
            ui.connectionResult = result
            ui.isTestingConnection = false
        }
    }

    // MARK: - Appearance, Menu Bar Progress & Task Completion Notifications Tab

    private var appearanceAndNotificationTab: some View {
        let globalBG = backgroundStore.preferences.globalDefault

        return VStack(alignment: .leading, spacing: 12) {
            ScrollView {
                Form {
                    Section("电脑顶部导航栏（菜单栏）") {
                        Toggle(
                            "在顶部导航栏显示实时任务进度",
                            isOn: $notificationService.preferences.menuBarProgressEnabled
                        )

                        Text("开启后，macOS 顶部状态栏会常驻智囊团图标，Agent 执行任务时实时显示进度环、完成比与耗时；点击可查看全部进行中任务并一键跳转或停止。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    Section("任务与审批提醒音效") {
                        Toggle(
                            "任务完成与请求批准时发送消息提示",
                            isOn: $notificationService.preferences.completionNotificationEnabled
                        )

                        Toggle(
                            "仅在应用处于后台时发送提醒",
                            isOn: $notificationService.preferences.notifyOnlyWhenBackground
                        )
                        .disabled(!notificationService.preferences.completionNotificationEnabled && !notificationService.preferences.anySoundEnabled)

                        Toggle(
                            "任务完成时播放提示音效",
                            isOn: $notificationService.preferences.completionSoundEnabled
                        )

                        HStack(spacing: 10) {
                            Picker("完成提示音", selection: $notificationService.preferences.completionSoundName) {
                                ForEach(NotificationSoundOption.all) { option in
                                    Text(option.displayName).tag(option.id)
                                }
                            }
                            .disabled(!notificationService.preferences.completionSoundEnabled)
                            .onChange(of: notificationService.preferences.completionSoundName) { _, newName in
                                notificationService.previewSound(named: newName)
                            }

                            Button {
                                notificationService.previewSound()
                            } label: {
                                Label("试听", systemImage: "play.fill")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                            .disabled(!notificationService.preferences.completionSoundEnabled)
                        }

                        Toggle(
                            "Agent 请求批准操作时播放提示音效",
                            isOn: $notificationService.preferences.approvalSoundEnabled
                        )

                        HStack(spacing: 10) {
                            Picker("审批提示音", selection: $notificationService.preferences.approvalSoundName) {
                                ForEach(NotificationSoundOption.all) { option in
                                    Text(option.displayName).tag(option.id)
                                }
                            }
                            .disabled(!notificationService.preferences.approvalSoundEnabled)
                            .onChange(of: notificationService.preferences.approvalSoundName) { _, newName in
                                notificationService.previewApprovalSound(named: newName)
                            }

                            Button {
                                notificationService.previewApprovalSound()
                            } label: {
                                Label("试听", systemImage: "play.fill")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                            .disabled(!notificationService.preferences.approvalSoundEnabled)
                        }

                        HStack(spacing: 10) {
                            Text("音效音量")
                            Slider(
                                value: $notificationService.preferences.completionSoundVolume,
                                in: 0.1...1.0
                            )
                            .disabled(!notificationService.preferences.anySoundEnabled)
                            Text("\(Int(notificationService.preferences.completionSoundVolume * 100))%")
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                                .frame(width: 38, alignment: .trailing)
                        }

                        HStack(spacing: 8) {
                            notificationAuthStatusLabel
                            Spacer()
                            if notificationService.isRunningInAppBundle {
                                if notificationService.authorizationStatus == .denied {
                                    Button("打开系统通知设置") {
                                        notificationService.openSystemNotificationSettings()
                                    }
                                    .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, defaultForeground: .accentColor, horizontalPadding: 6, verticalPadding: 2))
                                    .font(.caption)
                                } else if notificationService.authorizationStatus == .notDetermined {
                                    Button("授予通知权限") {
                                        notificationService.requestAuthorization()
                                    }
                                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                                }
                            }
                        }

                        HStack(spacing: 8) {
                            Text("提醒测试")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                            Spacer()
                            Button {
                                notificationService.notifyApprovalRequired(
                                    conversationID: vm.currentConversation?.id ?? "",
                                    conversationTitle: vm.currentConversation?.title ?? "测试提醒",
                                    conversationType: vm.currentConversation?.type ?? "direct",
                                    agentName: vm.selectedAgent?.name ?? "智囊团 Agent",
                                    toolDisplayName: "执行本机操作",
                                    forceAlert: true
                                )
                            } label: {
                                Label("测试审批提醒", systemImage: "hand.raised.fill")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                            Button {
                                let sample = TaskCompletionSummary(
                                    conversationID: vm.currentConversation?.id ?? "",
                                    conversationTitle: vm.currentConversation?.title ?? "测试提醒",
                                    conversationType: vm.currentConversation?.type ?? "direct",
                                    agentNames: [vm.selectedAgent?.name ?? "智囊团 Agent"],
                                    succeeded: true,
                                    totalDurationSeconds: 3.2,
                                    previewText: "这是一条测试任务完成通知，音效与消息提示均已正常工作。"
                                )
                                notificationService.notifyTaskCompleted(sample, forceAlert: true)
                            } label: {
                                Label("测试完成提醒", systemImage: "bell.badge")
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                        }
                    }

                    Section("全局默认聊天背景") {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("当前默认：\(globalBG.displayLabel)")
                                    .font(.callout)
                                Text("右键任意聊天框即可为单个会话快速更换预设或自定义背景图片")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            if globalBG.isCustomSurface {
                                Button("恢复默认") {
                                    backgroundStore.resetBackground(for: nil, resetGlobal: true)
                                }
                                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                            }
                            Button("选择背景…") {
                                ui.showGlobalBackgroundSheet = true
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                        }

                        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 4), spacing: 8) {
                            ForEach(ChatBackgroundPreset.builtInPresets) { preset in
                                ChatBackgroundSwatchView(
                                    preset: preset,
                                    customHexColor: nil,
                                    customImage: nil,
                                    isSelected: globalBG.preset == preset
                                ) {
                                    backgroundStore.setPreset(preset, for: nil, applyGlobally: true)
                                }
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
                .formStyle(.grouped)
            }
            .frame(minHeight: 380, maxHeight: 480)
        }
    }

    @ViewBuilder
    private var notificationAuthStatusLabel: some View {
        if !notificationService.isRunningInAppBundle {
            Label("当前为非 .app 调试运行，将使用音效 + 应用内提示", systemImage: "info.circle")
                .font(.caption)
                .foregroundStyle(.secondary)
        } else {
            switch notificationService.authorizationStatus {
            case .authorized, .provisional, .ephemeral:
                Label("系统通知权限已开启", systemImage: "checkmark.circle.fill")
                    .font(.caption)
                    .foregroundStyle(.green)
            case .denied:
                Label("系统通知权限已关闭（音效仍会播放）", systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(.orange)
            default:
                Label("等待授予系统通知权限", systemImage: "bell")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }
}
