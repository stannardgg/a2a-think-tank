import SwiftUI

@MainActor
private final class ScheduledAgentsUIState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var showEditor: Bool = false
    @Published var editingTask: ScheduledAgentTaskModel?
    @Published var pendingDeleteTask: ScheduledAgentTaskModel?
}

/// Manages recurring scheduled agents, including the built-in "定时清理沙箱缓存" agent.
struct ScheduledAgentsView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = ScheduledAgentsUIState()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            headerRow

            Picker("", selection: $ui.selectedTab) {
                Text("定时任务 (\(vm.scheduledAgentTasks.count))").tag(0)
                Text("执行记录 (\(vm.scheduledAgentRuns.count))").tag(1)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            if ui.selectedTab == 0 {
                tasksListTab
            } else {
                runsHistoryTab
            }
        }
        .padding(20)
        .frame(minWidth: 580, idealWidth: 680, maxWidth: 780, minHeight: 460, idealHeight: 560, maxHeight: 680)
        .onAppear {
            Task {
                await vm.refreshScheduledAgents()
                await vm.refreshScheduledAgentRuns()
            }
        }
        .sheet(isPresented: $ui.showEditor) {
            ScheduledAgentTaskEditorSheet(
                existing: ui.editingTask,
                agents: vm.agents,
                isSaving: vm.isSavingScheduledTask,
                onCancel: { ui.showEditor = false },
                onSaveCreate: { req in
                    Task {
                        if await vm.createScheduledAgentTask(req) {
                            ui.showEditor = false
                        }
                    }
                },
                onSaveUpdate: { id, req in
                    Task {
                        if await vm.updateScheduledAgentTask(id: id, req) {
                            ui.showEditor = false
                        }
                    }
                }
            )
        }
        .confirmationDialog(
            ui.pendingDeleteTask.map { "确认删除定时任务「\($0.name)」？" } ?? "",
            isPresented: Binding(
                get: { ui.pendingDeleteTask != nil },
                set: { if !$0 { ui.pendingDeleteTask = nil } }
            ),
            titleVisibility: .visible,
            presenting: ui.pendingDeleteTask
        ) { task in
            Button("确认删除", role: .destructive) {
                ui.pendingDeleteTask = nil
                Task { await vm.deleteScheduledAgentTask(task) }
            }
            Button("取消", role: .cancel) {
                ui.pendingDeleteTask = nil
            }
        } message: { _ in
            Text("删除后该定时任务及其执行记录将被移除，关联的 Agent 与对话历史会保留。")
        }
    }

    private var headerRow: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text("定时 Agent")
                    .font(.title2.bold())
                Text("后台按计划自动巡检并执行清理或分析任务，内置「定时清理沙箱缓存」并自动保护运行中的沙箱。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer(minLength: 8)

            AsyncActionButton(
                isLoading: vm.isLoadingScheduledAgents,
                loadingTitle: "刷新中…",
                spinnerTint: .accentColor
            ) {
                Task {
                    await vm.refreshScheduledAgents()
                    await vm.refreshScheduledAgentRuns()
                }
            } label: {
                Label("刷新", systemImage: "arrow.clockwise")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

            Button {
                ui.editingTask = nil
                ui.showEditor = true
            } label: {
                Label("新建定时任务", systemImage: "plus")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))

            Button("关闭") {
                vm.showScheduledAgentsSheet = false
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .keyboardShortcut(.cancelAction)
        }
    }

    private var tasksListTab: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if vm.builtInSandboxCleanupTask == nil {
                    HStack(spacing: 10) {
                        Image(systemName: "clock.arrow.circlepath")
                            .font(.title3)
                            .foregroundStyle(.tint)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("尚未启用内置「定时清理沙箱缓存 Agent」")
                                .font(.callout.weight(.semibold))
                            Text("一键创建并开启周期性清理 QA 沙箱目录、临时沙箱缓存与孤儿残片的定时 Agent。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Spacer()
                        AsyncActionButton(
                            isLoading: vm.isSavingScheduledTask,
                            loadingTitle: "启用中…",
                            spinnerTint: .white
                        ) {
                            Task { _ = await vm.ensureSandboxCleanerScheduledAgent() }
                        } label: {
                            Label("一键启用", systemImage: "sparkles")
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                    }
                    .padding(12)
                    .background(Color.accentColor.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                    .overlay(
                        RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                            .strokeBorder(Color.accentColor.opacity(0.30), lineWidth: 1)
                    )
                }

                if vm.scheduledAgentTasks.isEmpty {
                    VStack(spacing: 10) {
                        Image(systemName: "calendar.badge.clock")
                            .font(.system(size: 32))
                            .foregroundStyle(.secondary)
                        Text("暂无定时 Agent 任务")
                            .font(.headline)
                        Text("可点击右上角「新建定时任务」，或一键恢复内置的「定时清理沙箱缓存」。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 48)
                } else {
                    ForEach(vm.scheduledAgentTasks) { task in
                        taskCard(task)
                    }
                }
            }
            .padding(.vertical, 2)
        }
    }

    private func taskCard(_ task: ScheduledAgentTaskModel) -> some View {
        let isRunning = vm.runningScheduledTaskIDs.contains(task.id)
        let agentName = vm.agentName(for: task.agentID)
        let agentAvatar = vm.agentAvatar(for: task.agentID)
        let cfg = task.parsedSandboxConfig

        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: task.isSandboxCleanup ? "clock.arrow.circlepath" : (agentAvatar.isEmpty ? "brain.head.profile" : agentAvatar))
                    .font(.title3)
                    .foregroundStyle(task.enabled ? Color.accentColor : Color.secondary)
                    .frame(width: 32, height: 32)
                    .background((task.enabled ? Color.accentColor : Color.secondary).opacity(0.12), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(task.name)
                            .font(.headline)
                        StatusPill(
                            text: task.isSandboxCleanup ? "清理沙箱缓存" : "定时对话",
                            color: task.isSandboxCleanup ? .teal : .indigo,
                            icon: task.isSandboxCleanup ? "trash.slash" : "bubble.left.and.text.bubble.right"
                        )
                        StatusPill(
                            text: task.scheduleDisplayLabel,
                            color: task.enabled ? .accentColor : .secondary,
                            icon: "clock"
                        )
                        if !task.enabled {
                            StatusPill(text: "已暂停", color: .orange)
                        }
                    }

                    if !task.description.isEmpty {
                        Text(task.description)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }

                    HStack(spacing: 10) {
                        if !task.agentID.isEmpty {
                            Label("关联 Agent：\(agentName)", systemImage: "person.crop.circle")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                        if task.isSandboxCleanup {
                            let retentionText = (cfg.forceAll || cfg.sandboxMaxAgeHours == 0)
                                ? "策略：立即清理全部非运行中沙箱"
                                : "策略：清理超 \(cfg.sandboxMaxAgeHours) 小时沙箱"
                            Text(retentionText)
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                Spacer(minLength: 8)

                Toggle("", isOn: Binding(
                    get: { task.enabled },
                    set: { newVal in
                        Task { await vm.toggleScheduledAgentTask(task, enabled: newVal) }
                    }
                ))
                .labelsHidden()
                .toggleStyle(.switch)
                .controlSize(.small)
                .help(task.enabled ? "点击暂停该定时任务" : "点击启用该定时任务")
            }

            Divider()

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 12) {
                    if let lastRunAt = task.lastRunAt {
                        let statusColor: Color = task.lastStatus == "failed" ? .red : .green
                        HStack(spacing: 4) {
                            Circle().fill(statusColor).frame(width: 6, height: 6)
                            Text("上次执行：\(Self.formatTimestamp(lastRunAt))")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                    } else {
                        Text("尚未执行过")
                            .font(.caption2)
                            .foregroundStyle(.tertiary)
                    }

                    if task.enabled, let nextRun = task.nextRunAt {
                        Text("下次计划：\(Self.formatTimestamp(nextRun))")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }

                    Spacer()

                    if task.totalRuns > 0 {
                        Text("累计 \(task.totalRuns) 次 · 共释放 \(Self.formatBytes(task.totalBytesFreed))")
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }

                if let summary = task.lastSummary, !summary.isEmpty {
                    Text(summary)
                        .font(.caption)
                        .foregroundStyle(task.lastStatus == "failed" ? Color.red : Color.primary)
                        .lineLimit(2)
                }
            }

            HStack(spacing: 8) {
                AsyncActionButton(
                    isLoading: isRunning,
                    loadingTitle: "执行中…",
                    spinnerTint: .white
                ) {
                    Task { _ = await vm.runScheduledAgentTaskNow(task) }
                } label: {
                    Label(task.isSandboxCleanup ? "立即清理" : "立即执行", systemImage: "play.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))

                Button {
                    ui.editingTask = task
                    ui.showEditor = true
                } label: {
                    Label("编辑策略", systemImage: "slider.horizontal.3")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                if !task.agentID.isEmpty {
                    Button {
                        vm.showScheduledAgentsSheet = false
                        vm.select(.agent(task.agentID))
                    } label: {
                        Label("打开 Agent 对话", systemImage: "bubble.left")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }

                Spacer()

                Button(role: .destructive) {
                    ui.pendingDeleteTask = task
                } label: {
                    Image(systemName: "trash")
                        .font(.caption)
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, size: 26, isDestructive: true))
                .help("删除此定时任务")
            }
        }
        .padding(14)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                .strokeBorder(task.enabled ? Color.accentColor.opacity(0.24) : AppTheme.subtleBorder, lineWidth: 1)
        )
    }

    private var runsHistoryTab: some View {
        ScrollView {
            if vm.scheduledAgentRuns.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "clock.badge.checkmark")
                        .font(.system(size: 30))
                        .foregroundStyle(.secondary)
                    Text("暂无定时任务执行记录")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 52)
            } else {
                LazyVStack(alignment: .leading, spacing: 8) {
                    ForEach(vm.scheduledAgentRuns) { run in
                        runRow(run)
                    }
                }
                .padding(.vertical, 2)
            }
        }
    }

    private func runRow(_ run: ScheduledAgentRunModel) -> some View {
        let taskName = vm.scheduledAgentTasks.first(where: { $0.id == run.taskID })?.name ?? "定时任务"
        let triggerLabel = run.trigger == "manual" ? "手动" : "定时"
        let isFailed = run.status == "failed"

        return HStack(alignment: .top, spacing: 10) {
            Image(systemName: isFailed ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                .font(.callout)
                .foregroundStyle(isFailed ? .red : .green)
                .padding(.top, 2)

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(taskName)
                        .font(.callout.weight(.semibold))
                    StatusPill(text: triggerLabel, color: run.trigger == "manual" ? .blue : .teal)
                    if run.bytesFreed > 0 {
                        StatusPill(text: "释放 \(Self.formatBytes(run.bytesFreed))", color: .green)
                    }
                    Spacer()
                    Text("\(Self.formatTimestamp(run.startedAt)) · \(run.durationMS)ms")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.tertiary)
                }

                Text(run.summary.isEmpty ? (run.errorMessage ?? "执行完成") : run.summary)
                    .font(.caption)
                    .foregroundStyle(isFailed ? Color.red : Color.secondary)
                    .textSelection(.enabled)
            }
        }
        .padding(10)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
    }

    private static func formatBytes(_ bytes: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: max(0, bytes), countStyle: .file)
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
}

// MARK: - Create / Edit Scheduled Agent Task Sheet

@MainActor
private final class ScheduledTaskEditorState: ObservableObject {
    @Published var name: String
    @Published var description: String
    @Published var taskKind: String
    @Published var agentID: String
    @Published var enabled: Bool
    @Published var scheduleType: String
    @Published var intervalMinutes: Int
    @Published var dailyTime: String
    @Published var prompt: String
    @Published var postToChat: Bool
    @Published var sandboxConfig: SandboxCleanupTaskConfigModel

    let editingID: String?

    init(existing: ScheduledAgentTaskModel?, agents: [AgentModel]) {
        self.editingID = existing?.id
        self.name = existing?.name ?? "定时清理沙箱缓存"
        self.description = existing?.description ?? "定期清理历史 QA 沙箱缓存、临时沙箱与上传残片"
        self.taskKind = existing?.taskKind ?? "sandbox_cache_cleanup"
        if let aid = existing?.agentID, !aid.isEmpty {
            self.agentID = aid
        } else if let cleaner = agents.first(where: { $0.presetKey == "scheduled_sandbox_cleaner" }) {
            self.agentID = cleaner.id
        } else {
            self.agentID = agents.first?.id ?? ""
        }
        self.enabled = existing?.enabled ?? true
        self.scheduleType = existing?.scheduleType ?? "interval"
        self.intervalMinutes = existing?.intervalMinutes ?? 60
        self.dailyTime = existing?.dailyTime ?? "03:00"
        self.prompt = existing?.prompt ?? ""
        self.postToChat = existing?.postToChat ?? true
        self.sandboxConfig = existing?.parsedSandboxConfig ?? .defaultConfig
    }
}

private struct ScheduledAgentTaskEditorSheet: View {
    @StateObject private var form: ScheduledTaskEditorState
    let agents: [AgentModel]
    let isSaving: Bool
    let onCancel: () -> Void
    let onSaveCreate: (CreateScheduledAgentTaskRequestModel) -> Void
    let onSaveUpdate: (String, UpdateScheduledAgentTaskRequestModel) -> Void

    init(
        existing: ScheduledAgentTaskModel?,
        agents: [AgentModel],
        isSaving: Bool,
        onCancel: @escaping () -> Void,
        onSaveCreate: @escaping (CreateScheduledAgentTaskRequestModel) -> Void,
        onSaveUpdate: @escaping (String, UpdateScheduledAgentTaskRequestModel) -> Void
    ) {
        _form = StateObject(wrappedValue: ScheduledTaskEditorState(existing: existing, agents: agents))
        self.agents = agents
        self.isSaving = isSaving
        self.onCancel = onCancel
        self.onSaveCreate = onSaveCreate
        self.onSaveUpdate = onSaveUpdate
    }

    private var canSave: Bool {
        guard !isSaving, !form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        if form.taskKind == "agent_prompt" {
            return !form.agentID.isEmpty && !form.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        return true
    }

    var body: some View {
        let baseIntervals = [15, 30, 60, 180, 360, 720, 1440]
        let intervalOptions = baseIntervals.contains(form.intervalMinutes)
            ? baseIntervals
            : (baseIntervals + [form.intervalMinutes]).sorted()

        VStack(alignment: .leading, spacing: 14) {
            Text(form.editingID == nil ? "新建定时 Agent 任务" : "编辑定时 Agent 策略")
                .font(.title3.bold())

            ScrollView {
                Form {
                    Section("基本信息") {
                        TextField("任务名称", text: $form.name)
                        TextField("描述（可选）", text: $form.description)

                        if form.editingID == nil {
                            Picker("任务类型", selection: $form.taskKind) {
                                Text("清理沙箱缓存（内置确定性清理）").tag("sandbox_cache_cleanup")
                                Text("定时向指定 Agent 发送指令").tag("agent_prompt")
                            }
                        }

                        Picker("关联 Agent", selection: $form.agentID) {
                            ForEach(agents) { ag in
                                Text(ag.name).tag(ag.id)
                            }
                        }

                        Toggle("启用该定时任务", isOn: $form.enabled)
                    }

                    Section("调度周期") {
                        Picker("触发方式", selection: $form.scheduleType) {
                            Text("按固定间隔").tag("interval")
                            Text("每天定时").tag("daily")
                        }
                        .pickerStyle(.segmented)

                        if form.scheduleType == "interval" {
                            Picker("执行间隔", selection: $form.intervalMinutes) {
                                ForEach(intervalOptions, id: \.self) { mins in
                                    Text(formatInterval(mins)).tag(mins)
                                }
                            }
                        } else {
                            TextField("每日执行时间（HH:MM，如 03:00）", text: $form.dailyTime)
                        }
                    }

                    if form.taskKind == "sandbox_cache_cleanup" {
                        Section("沙箱缓存清理范围") {
                            HStack(spacing: 6) {
                                ForEach([(title: "24小时", hrs: 24, force: false), (title: "3天", hrs: 72, force: false), (title: "7天", hrs: 168, force: false), (title: "全部非在途", hrs: 0, force: true)], id: \.title) { p in
                                    let selected = form.sandboxConfig.forceAll == p.force && form.sandboxConfig.sandboxMaxAgeHours == p.hrs
                                    Button(p.title) {
                                        form.sandboxConfig.sandboxMaxAgeHours = p.hrs
                                        form.sandboxConfig.forceAll = p.force
                                    }
                                    .buttonStyle(
                                        InteractivePillButtonStyle(
                                            tint: .accentColor,
                                            isEmphasized: selected,
                                            cornerRadius: AppTheme.Radius.sm,
                                            horizontalPadding: 8,
                                            verticalPadding: 4
                                        )
                                    )
                                    .font(.caption.weight(selected ? .semibold : .regular))
                                    .foregroundStyle(selected ? Color.accentColor : Color.primary)
                                }
                            }

                            Toggle("忽略保留时长，每次清理全部非运行中沙箱", isOn: $form.sandboxConfig.forceAll)

                            if !form.sandboxConfig.forceAll {
                                Stepper(value: $form.sandboxConfig.sandboxMaxAgeHours, in: 1...720, step: 6) {
                                    HStack {
                                        Text("沙箱保留时长")
                                        Spacer()
                                        Text("\(form.sandboxConfig.sandboxMaxAgeHours) 小时")
                                            .font(.callout.monospacedDigit())
                                            .foregroundStyle(.secondary)
                                    }
                                }
                            }

                            Toggle("清理系统临时沙箱缓存 (/tmp/thinktank_qa_sandboxes)", isOn: $form.sandboxConfig.cleanTempSandboxes)
                            Toggle("清理上传临时残片 (.upload-*) 与空目录", isOn: $form.sandboxConfig.cleanOrphanTempFiles)
                            Toggle("清理超期未绑定附件", isOn: $form.sandboxConfig.cleanUnboundAttachments)
                            Toggle("清理已删除会话的关联附件", isOn: $form.sandboxConfig.cleanDeletedConversationAttachments)
                            Toggle("将清理摘要写入关联 Agent 对话", isOn: $form.postToChat)
                        }
                    } else {
                        Section("定时执行指令 (Prompt)") {
                            TextEditor(text: $form.prompt)
                                .font(.body)
                                .frame(minHeight: 100)
                        }
                    }
                }
                .formStyle(.grouped)
            }
            .frame(minHeight: 340, maxHeight: 460)

            HStack {
                Spacer()
                Button("取消", action: onCancel)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                    .keyboardShortcut(.cancelAction)
                    .disabled(isSaving)

                AsyncActionButton(
                    isLoading: isSaving,
                    loadingTitle: "保存中…",
                    spinnerTint: .white,
                    isDisabled: !canSave
                ) {
                    submit()
                } label: {
                    Text("保存")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 74))
            }
        }
        .padding(20)
        .frame(minWidth: 480, idealWidth: 540, maxWidth: 620)
    }

    private func submit() {
        let trimmedName = form.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedDesc = form.description.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedDaily = form.dailyTime.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedPrompt = form.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let sbCfg: SandboxCleanupTaskConfigModel? = form.taskKind == "sandbox_cache_cleanup" ? form.sandboxConfig : nil

        if let id = form.editingID {
            onSaveUpdate(id, UpdateScheduledAgentTaskRequestModel(
                name: trimmedName,
                description: trimmedDesc,
                agentID: form.agentID,
                enabled: form.enabled,
                scheduleType: form.scheduleType,
                intervalMinutes: form.intervalMinutes,
                dailyTime: trimmedDaily,
                prompt: trimmedPrompt,
                sandboxConfig: sbCfg,
                postToChat: form.postToChat
            ))
        } else {
            onSaveCreate(CreateScheduledAgentTaskRequestModel(
                name: trimmedName,
                description: trimmedDesc,
                agentID: form.agentID,
                taskKind: form.taskKind,
                enabled: form.enabled,
                scheduleType: form.scheduleType,
                intervalMinutes: form.intervalMinutes,
                dailyTime: trimmedDaily,
                prompt: trimmedPrompt,
                sandboxConfig: sbCfg,
                postToChat: form.postToChat
            ))
        }
    }

    private func formatInterval(_ mins: Int) -> String {
        if mins >= 1440 && mins % 1440 == 0 {
            return "每 \(mins / 1440) 天"
        }
        if mins >= 60 && mins % 60 == 0 {
            return "每 \(mins / 60) 小时"
        }
        return "每 \(mins) 分钟"
    }
}
