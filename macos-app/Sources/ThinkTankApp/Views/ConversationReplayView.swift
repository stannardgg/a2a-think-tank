import SwiftUI

// MARK: - Replay Playback State

@MainActor
final class ReplayPlayerUIState: ObservableObject {
    @Published var isPlaying: Bool = false
    @Published var speed: Double = 1.0
    @Published var cursorIndex: Int = 0
    @Published var selectedMemberID: String = "all"
    @Published var selectedCategory: String = "all"

    private var playbackTask: Task<Void, Never>?

    func stopPlayback() {
        playbackTask?.cancel()
        playbackTask = nil
        if isPlaying { isPlaying = false }
    }

    private func finishPlayback() {
        playbackTask = nil
        isPlaying = false
    }

    func togglePlayback(filteredCount: Int) {
        guard filteredCount > 0 else { return }
        if isPlaying {
            stopPlayback()
            return
        }
        startPlayback(filteredCount: filteredCount)
    }

    private func startPlayback(filteredCount: Int) {
        stopPlayback()
        guard filteredCount > 0 else { return }
        if cursorIndex >= filteredCount - 1 {
            cursorIndex = 0
        }
        isPlaying = true
        let interval = max(0.22, 1.15 / max(speed, 1.0))
        playbackTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(interval))
                guard !Task.isCancelled, let self else { break }
                if self.cursorIndex >= filteredCount - 1 {
                    self.cursorIndex = max(0, filteredCount - 1)
                    self.finishPlayback()
                    break
                }
                self.cursorIndex += 1
            }
        }
    }

    func setSpeed(_ newSpeed: Double, filteredCount: Int) {
        guard newSpeed != speed else { return }
        speed = newSpeed
        if isPlaying {
            startPlayback(filteredCount: filteredCount)
        }
    }

    func stepForward(filteredCount: Int) {
        stopPlayback()
        guard filteredCount > 0 else { return }
        cursorIndex = min(max(cursorIndex + 1, 0), filteredCount - 1)
    }

    func stepBackward() {
        stopPlayback()
        cursorIndex = max(cursorIndex - 1, 0)
    }

    func jump(to index: Int, filteredCount: Int) {
        stopPlayback()
        guard filteredCount > 0 else {
            cursorIndex = 0
            return
        }
        cursorIndex = min(max(index, 0), filteredCount - 1)
    }

    func reset() {
        stopPlayback()
        cursorIndex = 0
    }
}

// MARK: - Replay View

struct ConversationReplayView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = ReplayPlayerUIState()

    private var timeline: ReplayTimelineModel? {
        vm.replayTimeline
    }

    private func filteredSteps(_ timeline: ReplayTimelineModel) -> [ReplayStepModel] {
        timeline.filteredSteps(
            memberID: ui.selectedMemberID == "all" ? nil : ui.selectedMemberID,
            category: ui.selectedCategory == "all" ? nil : ui.selectedCategory
        )
    }

    var body: some View {
        ZStack(alignment: .bottom) {
            VStack(spacing: 0) {
                headerBar
                Divider()
                if let err = vm.sheetErrorMessage {
                    InlineErrorBanner(message: err) {
                        vm.sheetErrorMessage = nil
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                }
                contentArea
            }
            if let toast = vm.toast {
                GlobalToastOverlay(
                    toast: toast,
                    onUndo: toast.undoTitle != nil ? { vm.triggerToastUndo() } : nil,
                    onDismiss: { vm.dismissToast() }
                )
                .padding(.bottom, 18)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
        }
        .frame(minWidth: 940, idealWidth: 1080, maxWidth: 1320, minHeight: 620, idealHeight: 760, maxHeight: 920)
        .background(Color(nsColor: .windowBackgroundColor))
        .onAppear {
            if vm.replayTimeline == nil && !vm.isLoadingReplay {
                Task { await vm.refreshReplay() }
            }
        }
        .onDisappear {
            ui.stopPlayback()
        }
    }

    // MARK: Header

    private var headerBar: some View {
        HStack(alignment: .center, spacing: 10) {
            Image(systemName: "clock.arrow.circlepath")
                .font(.title2)
                .foregroundStyle(.tint)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text("过程回放")
                        .font(.title3.bold())
                    if let cardID = timeline?.cardID ?? vm.replayCardFilterID, !cardID.isEmpty {
                        StatusPill(text: "结论卡范围", color: .purple)
                    } else {
                        StatusPill(text: "会话全量", color: .secondary)
                    }
                }
                Text(vm.currentConversation.map { "「\($0.title)」· 按真实时间戳回放发言、工具调用、QA 发现与结论卡节点" } ?? "按真实时间戳回放执行过程")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
            AsyncActionButton(
                isLoading: vm.isLoadingReplay,
                loadingTitle: "加载中…",
                spinnerTint: .accentColor
            ) {
                Task { await vm.refreshReplay() }
            } label: {
                Label("刷新", systemImage: "arrow.clockwise")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

            Button("关闭") {
                vm.closeReplay()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .keyboardShortcut(.cancelAction)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    // MARK: Content

    @ViewBuilder
    private var contentArea: some View {
        if vm.isLoadingReplay && timeline == nil {
            VStack(spacing: 10) {
                RotatingArcSpinner(size: 20, lineWidth: 2.2, tint: .accentColor)
                Text("正在构建过程回放时间线…")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if let timeline {
            let filtered = filteredSteps(timeline)
            if timeline.steps.isEmpty {
                emptyTimelineView
            } else {
                VStack(spacing: 0) {
                    filterBar(timeline: timeline, filtered: filtered)
                    Divider()
                    transportBar(timeline: timeline, filtered: filtered)
                    Divider()
                    if filtered.isEmpty {
                        VStack(spacing: 8) {
                            Image(systemName: "line.3.horizontal.decrease.circle")
                                .font(.largeTitle)
                                .foregroundStyle(.secondary)
                            Text("当前筛选条件下没有可回放的事件")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                            Button("重置筛选") {
                                ui.selectedMemberID = "all"
                                ui.selectedCategory = "all"
                                ui.reset()
                            }
                            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        HStack(spacing: 0) {
                            stepList(filtered: filtered)
                                .frame(maxWidth: .infinity, maxHeight: .infinity)
                            Divider()
                            detailPane(timeline: timeline, filtered: filtered)
                                .frame(width: 390)
                                .frame(maxHeight: .infinity)
                        }
                    }
                }
            }
        } else {
            emptyTimelineView
        }
    }

    private var emptyTimelineView: some View {
        VStack(spacing: 10) {
            Image(systemName: "clock.badge.questionmark")
                .font(.system(size: 38, weight: .light))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text("暂无可回放的过程数据")
                .font(.headline)
            Text("当前会话或所选结论卡范围内没有可回放的消息、工具调用或 QA 记录。")
                .font(.caption)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
            Button("重新加载") {
                Task { await vm.refreshReplay() }
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            .disabled(vm.isLoadingReplay)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .padding(32)
    }

    // MARK: Filter Bar

    private func filterBar(timeline: ReplayTimelineModel, filtered: [ReplayStepModel]) -> some View {
        HStack(spacing: 10) {
            Text("成员")
                .font(.caption)
                .foregroundStyle(.secondary)
            Picker("成员", selection: Binding(
                get: { ui.selectedMemberID },
                set: { newValue in
                    ui.selectedMemberID = newValue
                    ui.reset()
                }
            )) {
                Text("全部成员").tag("all")
                ForEach(timeline.participants) { participant in
                    Text(participant.name).tag(participant.id)
                }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .frame(width: 136)
            .controlSize(.small)
            .accessibilityLabel("按成员筛选")

            Text("事件类型")
                .font(.caption)
                .foregroundStyle(.secondary)
                .padding(.leading, 4)
            Picker("事件类型", selection: Binding(
                get: { ui.selectedCategory },
                set: { newValue in
                    ui.selectedCategory = newValue
                    ui.reset()
                }
            )) {
                Text("全部").tag("all")
                Text("发言轮次").tag("agent_turn")
                Text("工具调用").tag(ReplayStepModel.EventType.toolCall)
                Text("QA 发现").tag(ReplayStepModel.EventType.qaFinding)
                Text("结论卡").tag(ReplayStepModel.EventType.conclusionCard)
            }
            .labelsHidden()
            .pickerStyle(.segmented)
            .frame(width: 330)
            .controlSize(.small)
            .accessibilityLabel("按事件类型筛选")

            Spacer(minLength: 6)
            Text("共 \(filtered.count) / \(timeline.steps.count) 步")
                .font(.caption.monospacedDigit())
                .foregroundStyle(.secondary)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }

    // MARK: Transport Bar

    private func transportBar(timeline: ReplayTimelineModel, filtered: [ReplayStepModel]) -> some View {
        let cursor = clampedCursor(filtered.count)
        let current = filtered.indices.contains(cursor) ? filtered[cursor] : nil
        return VStack(spacing: 8) {
            HStack(spacing: 10) {
                HStack(spacing: 4) {
                    Button {
                        ui.stepBackward()
                    } label: {
                        Image(systemName: "chevron.left.to.line")
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 7, verticalPadding: 4))
                    .disabled(filtered.isEmpty || cursor <= 0)
                    .help("上一步")
                    .accessibilityLabel("上一步")

                    Button {
                        ui.togglePlayback(filteredCount: filtered.count)
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: ui.isPlaying ? "pause.fill" : "play.fill")
                            Text(ui.isPlaying ? "暂停" : "播放")
                        }
                        .frame(minWidth: 58)
                    }
                    .buttonStyle(
                        InteractivePillButtonStyle(
                            tint: .accentColor,
                            isEmphasized: true,
                            cornerRadius: AppTheme.Radius.sm,
                            horizontalPadding: 10,
                            verticalPadding: 5
                        )
                    )
                    .disabled(filtered.isEmpty)
                    .help(ui.isPlaying ? "暂停自动步进" : "按时间顺序自动步进播放")
                    .accessibilityLabel(ui.isPlaying ? "暂停播放" : "开始播放")

                    Button {
                        ui.stepForward(filteredCount: filtered.count)
                    } label: {
                        Image(systemName: "chevron.right.to.line")
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 7, verticalPadding: 4))
                    .disabled(filtered.isEmpty || cursor >= filtered.count - 1)
                    .help("下一步")
                    .accessibilityLabel("下一步")
                }

                Picker("倍速", selection: Binding(
                    get: { ui.speed },
                    set: { newSpeed in
                        ui.setSpeed(newSpeed, filteredCount: filtered.count)
                    }
                )) {
                    Text("1x").tag(1.0)
                    Text("2x").tag(2.0)
                    Text("4x").tag(4.0)
                }
                .labelsHidden()
                .pickerStyle(.segmented)
                .frame(width: 132)
                .controlSize(.small)
                .help("调整自动播放倍速")
                .accessibilityLabel("播放倍速")

                Button("回到开头") {
                    ui.jump(to: 0, filteredCount: filtered.count)
                }
                .buttonStyle(InteractiveGhostButtonStyle(tint: .secondary, horizontalPadding: 7, verticalPadding: 3))
                .font(.caption)
                .disabled(cursor == 0)

                Spacer(minLength: 6)

                if let current {
                    Text("步骤 \(cursor + 1) / \(filtered.count)")
                        .font(.caption.weight(.semibold).monospacedDigit())
                    Text("时间点 \(formatDuration(current.offsetMS))")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
                Text("总时长 \(formatDuration(timeline.totalDurationMS))")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }

            if filtered.count > 1 {
                Slider(
                    value: Binding(
                        get: { Double(cursor) },
                        set: { newValue in
                            let idx = Int(newValue.rounded())
                            if idx != cursor {
                                ui.jump(to: idx, filteredCount: filtered.count)
                            }
                        }
                    ),
                    in: 0...Double(filtered.count - 1),
                    step: 1
                )
                .controlSize(.small)
                .accessibilityLabel("时间轴步骤进度")
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private func clampedCursor(_ count: Int) -> Int {
        guard count > 0 else { return 0 }
        return min(max(ui.cursorIndex, 0), count - 1)
    }

    // MARK: Step List

    private func stepList(filtered: [ReplayStepModel]) -> some View {
        let cursor = clampedCursor(filtered.count)
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(filtered.enumerated()), id: \.offset) { idx, step in
                        stepRow(step: step, index: idx, cursor: cursor, total: filtered.count)
                            .id(stepListAnchorID(step: step, index: idx))
                    }
                }
                .padding(10)
            }
            .onChange(of: cursor) { _, newValue in
                guard newValue >= 0, newValue < filtered.count else { return }
                withAnimation(.easeInOut(duration: 0.18)) {
                    proxy.scrollTo(stepListAnchorID(step: filtered[newValue], index: newValue), anchor: .center)
                }
            }
        }
    }

    private func stepListAnchorID(step: ReplayStepModel, index: Int) -> String {
        "\(index)|\(step.id)"
    }

    private func stepRow(step: ReplayStepModel, index: Int, cursor: Int, total: Int) -> some View {
        let isCurrent = index == cursor
        let isPast = index < cursor
        let tint = eventTint(step.eventType)
        return Button {
            ui.jump(to: index, filteredCount: total)
        } label: {
            HStack(alignment: .center, spacing: 9) {
                Text("\(step.stepIndex)")
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.secondary)
                    .frame(width: 24, alignment: .trailing)

                ZStack {
                    Circle()
                        .fill(tint.opacity(isCurrent ? 0.22 : 0.12))
                        .frame(width: 26, height: 26)
                    Image(systemName: step.symbolName)
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(tint)
                }

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 5) {
                        Text(step.eventLabel)
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(tint)
                        if step.eventType != ReplayStepModel.EventType.userPrompt {
                            Text(step.displayName)
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.primary)
                                .lineLimit(1)
                        }
                    }
                    Text(step.title.isEmpty ? step.detailText : step.title)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }

                Spacer(minLength: 4)

                VStack(alignment: .trailing, spacing: 2) {
                    Text(formatDuration(step.offsetMS))
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                    HStack(spacing: 4) {
                        if step.durationMS > 0 {
                            Text("\(step.durationMS)ms")
                                .font(.caption2.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                        if let risk = step.metadataString("risk_level") {
                            StatusPill(text: riskLabel(risk), color: riskColor(risk))
                        }
                        if let severity = step.metadataString("severity") {
                            StatusPill(text: severityLabel(severity), color: severityColor(severity))
                        }
                    }
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 7)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                isCurrent ? tint.opacity(0.13) : (isPast ? AppTheme.subtleFill.opacity(0.6) : Color.clear),
                in: RoundedRectangle(cornerRadius: AppTheme.Radius.md)
            )
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(isCurrent ? tint.opacity(0.55) : Color.clear, lineWidth: 1.2)
            )
            .opacity(isPast || isCurrent ? 1.0 : 0.52)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("步骤 \(index + 1)，\(step.eventLabel)，\(step.title)，\(step.displayName)")
    }

    // MARK: Detail Pane

    private func detailPane(timeline: ReplayTimelineModel, filtered: [ReplayStepModel]) -> some View {
        let cursor = clampedCursor(filtered.count)
        return Group {
            if filtered.indices.contains(cursor) {
                stepDetailView(step: filtered[cursor], timeline: timeline)
            } else {
                Text("请选择一个步骤")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
    }

    private func stepDetailView(step: ReplayStepModel, timeline: ReplayTimelineModel) -> some View {
        let tint = eventTint(step.eventType)
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: step.symbolName)
                    .foregroundStyle(tint)
                Text(step.eventLabel)
                    .font(.caption.weight(.bold))
                    .foregroundStyle(tint)
                StatusPill(text: "步骤 #\(step.stepIndex)", color: .secondary)
                Spacer()
            }

            Text(step.title.isEmpty ? step.eventLabel : step.title)
                .font(.headline)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)

            VStack(alignment: .leading, spacing: 4) {
                detailRow("发言人 / 专家", step.displayName)
                detailRow("时间偏移", formatDuration(step.offsetMS))
                if step.timestampMS > 0 {
                    detailRow("时间戳", formatTimestamp(step.timestampMS))
                }
                if step.durationMS > 0 {
                    detailRow("耗时", "\(step.durationMS)ms")
                }
                if step.tokens > 0 {
                    detailRow("Tokens", "\(step.tokens)")
                }
                if let status = step.status, !status.isEmpty {
                    detailRow("状态", statusLabel(status))
                }
                if let msgID = step.messageID, !msgID.isEmpty {
                    detailRow("消息 ID", msgID)
                }
                if let runID = step.taskRunID, !runID.isEmpty {
                    detailRow("任务运行 ID", runID)
                }
                if let execID = step.toolExecutionID, !execID.isEmpty {
                    detailRow("工具执行 ID", execID)
                }
            }
            .font(.caption)

            if let metadata = step.metadata, !metadata.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("元数据")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.secondary)
                    ForEach(metadata.keys.sorted(), id: \.self) { key in
                        HStack(alignment: .top, spacing: 6) {
                            Text(key)
                                .font(.system(size: 10.5, weight: .medium, design: .monospaced))
                                .foregroundStyle(.secondary)
                            Text(metadata[key]?.displayText ?? "")
                                .font(.system(size: 10.5, design: .monospaced))
                                .foregroundStyle(.primary)
                                .textSelection(.enabled)
                        }
                    }
                }
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            }

            Divider()

            HStack {
                Text("完整内容 / 输入输出")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                Spacer()
                if step.content != nil || step.summary != nil {
                    Text("\(step.detailText.count) 字")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
            }

            ScrollView {
                Text(step.detailText.isEmpty ? "（该步骤没有可展示的文本内容）" : step.detailText)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(step.detailText.isEmpty ? .secondary : .primary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(AppTheme.Surface.codeWell, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

            HStack(spacing: 8) {
                if let msgID = step.messageID, !msgID.isEmpty {
                    Button {
                        Task { await vm.jumpToMessageFromReplay(msgID) }
                    } label: {
                        Label("跳回主对话消息", systemImage: "arrowshape.turn.up.left.fill")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                    .help("关闭回放并滚动定位到原消息")
                }
                if let execID = step.toolExecutionID, !execID.isEmpty {
                    Button {
                        vm.jumpToToolExecutionFromReplay(execID)
                    } label: {
                        Label("查看工具执行", systemImage: "wrench.and.screwdriver")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .help("在 Harness 审计日志中定位该工具执行")
                }
                if step.isConclusionCard {
                    Button {
                        let cardID = step.metadataString("card_id") ?? timeline.cardID
                        vm.jumpToConclusionCardFromReplay(cardID: cardID)
                    } label: {
                        Label("查看结论卡", systemImage: "doc.text.magnifyingglass")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color(nsColor: .controlBackgroundColor))
    }

    private func detailRow(_ label: String, _ value: String) -> some View {
        HStack(alignment: .top, spacing: 6) {
            Text(label)
                .foregroundStyle(.secondary)
                .frame(width: 86, alignment: .leading)
            Text(value)
                .foregroundStyle(.primary)
                .textSelection(.enabled)
                .lineLimit(2)
                .truncationMode(.middle)
        }
    }

    // MARK: Formatting & Tint Helpers

    private func eventTint(_ eventType: String) -> Color {
        switch eventType {
        case ReplayStepModel.EventType.userPrompt: return .blue
        case ReplayStepModel.EventType.agentTurnStart: return .indigo
        case ReplayStepModel.EventType.agentTurnComplete: return .green
        case ReplayStepModel.EventType.toolCall: return .orange
        case ReplayStepModel.EventType.qaFinding: return .red
        case ReplayStepModel.EventType.conclusionCard: return .purple
        default: return .secondary
        }
    }

    private func riskColor(_ risk: String) -> Color {
        switch risk {
        case "read": return .green
        case "write": return .orange
        case "exec", "high": return .red
        default: return .secondary
        }
    }

    private func riskLabel(_ risk: String) -> String {
        switch risk {
        case "read": return "只读"
        case "write": return "写入"
        case "exec": return "执行"
        case "high": return "高风险"
        default: return risk
        }
    }

    private func severityColor(_ severity: String) -> Color {
        switch severity {
        case "critical", "high": return .red
        case "medium": return .orange
        case "low": return .yellow
        default: return .secondary
        }
    }

    private func severityLabel(_ severity: String) -> String {
        switch severity {
        case "critical": return "严重"
        case "high": return "高危"
        case "medium": return "中危"
        case "low": return "低危"
        default: return severity
        }
    }

    private func statusLabel(_ status: String) -> String {
        switch status {
        case "completed", "done": return "已完成"
        case "failed", "error": return "失败"
        case "running": return "进行中"
        case "canceled": return "已取消"
        case "awaiting_approval": return "等待确认"
        default: return status
        }
    }

    private func formatDuration(_ ms: Int64) -> String {
        guard ms > 0 else { return "0.0s" }
        let totalSeconds = Double(ms) / 1000.0
        if totalSeconds < 60 {
            return String(format: "%.1fs", totalSeconds)
        }
        let minutes = Int(totalSeconds) / 60
        let seconds = Int(totalSeconds) % 60
        return String(format: "%d:%02d", minutes, seconds)
    }

    private func formatTimestamp(_ ms: Int64) -> String {
        let date = Date(timeIntervalSince1970: Double(ms) / 1000.0)
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.dateFormat = "yyyy-MM-dd HH:mm:ss"
        return formatter.string(from: date)
    }
}
