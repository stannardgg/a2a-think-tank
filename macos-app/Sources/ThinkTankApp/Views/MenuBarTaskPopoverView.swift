import SwiftUI

/// Rich popover presented from the macOS top menu bar showing live task progress,
/// per-agent elapsed processing times, recent completion logs, and quick sound/notification controls.
struct MenuBarTaskPopoverView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @ObservedObject var sidecar: SidecarManager
    @ObservedObject var wsClient: WebSocketClient
    @ObservedObject var notificationService: TaskNotificationService
    let onActivateMainWindow: () -> Void
    let onJumpToConversation: (String, String) -> Void

    var body: some View {
        let snapshot = vm.globalTaskProgressSnapshot()

        VStack(spacing: 0) {
            popoverHeader
            Divider()

            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if snapshot.isActive {
                        TimelineView(.periodic(from: .now, by: 0.5)) { ctx in
                            activeTasksSection(snapshot: snapshot, now: ctx.date)
                        }
                    } else {
                        idleStatusCard
                    }

                    recentCompletionsSection
                }
                .padding(14)
            }
            .frame(maxHeight: 280)

            Divider()
            notificationFooterBar
        }
        .frame(width: 368)
    }

    private var popoverHeader: some View {
        HStack(spacing: 8) {
            Image(systemName: "brain.head.profile")
                .font(.callout.weight(.semibold))
                .foregroundStyle(.tint)
                .frame(width: 24, height: 24)
                .background(Color.accentColor.opacity(0.14), in: RoundedRectangle(cornerRadius: 6))

            VStack(alignment: .leading, spacing: 1) {
                Text("A2A Agents 智囊团")
                    .font(.callout.weight(.semibold))
                HStack(spacing: 5) {
                    Circle()
                        .fill(connectionDotColor)
                        .frame(width: 6, height: 6)
                    Text(connectionSummary)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 6)

            Button {
                let shouldEnable = !notificationService.preferences.anySoundEnabled
                notificationService.preferences.completionSoundEnabled = shouldEnable
                notificationService.preferences.approvalSoundEnabled = shouldEnable
            } label: {
                Image(systemName: notificationService.preferences.anySoundEnabled ? "speaker.wave.2.fill" : "speaker.slash.fill")
                    .font(.caption)
                    .contentTransition(.symbolEffect(.replace))
            }
            .buttonStyle(
                InteractiveIconCircleButtonStyle(
                    tint: notificationService.preferences.anySoundEnabled ? .accentColor : .secondary,
                    hoverTint: .accentColor,
                    size: 26
                )
            )
            .help(notificationService.preferences.anySoundEnabled ? "提示音效已开启（点击静音）" : "提示音效已关闭（点击开启）")

            Button("打开窗口") {
                onActivateMainWindow()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }

    private func activeTasksSection(snapshot: GlobalTaskProgressSnapshot, now: Date) -> some View {
        let totalElapsed = snapshot.earliestActiveStart.map { max(0, now.timeIntervalSince($0)) } ?? 0
        let activeConvIDs = Array(Set(snapshot.activeTasks.map(\.conversationID))).sorted()

        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label("进行中的任务", systemImage: "bolt.circle.fill")
                    .font(.caption.bold())
                    .foregroundStyle(.tint)
                Spacer()
                if snapshot.totalInActiveRounds > 1 {
                    let pct = Int(((snapshot.progressFraction ?? 0) * 100).rounded())
                    Text("\(snapshot.completedInActiveRounds)/\(snapshot.totalInActiveRounds) (\(pct)%) · \(TaskDurationFormatter.liveString(seconds: totalElapsed))")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.primary)
                } else {
                    Text("已耗时 \(TaskDurationFormatter.liveString(seconds: totalElapsed))")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundStyle(.primary)
                }
            }

            if let fraction = snapshot.progressFraction {
                ProgressView(value: max(0.06, fraction))
                    .tint(snapshot.awaitingApprovalCount > 0 ? .orange : .accentColor)
            } else {
                ProgressView()
                    .progressViewStyle(.linear)
                    .tint(snapshot.awaitingApprovalCount > 0 ? .orange : .accentColor)
            }

            VStack(spacing: 6) {
                ForEach(snapshot.activeRoundTasks) { task in
                    activeTaskRow(task: task, now: now)
                }
            }

            if !activeConvIDs.isEmpty {
                HStack(spacing: 6) {
                    Spacer()
                    ForEach(activeConvIDs, id: \.self) { convID in
                        Button(role: .destructive) {
                            Task { await vm.stopStreaming(conversationID: convID) }
                        } label: {
                            Label(
                                activeConvIDs.count == 1 ? "停止当前任务" : "停止「\(vm.conversationTitle(for: convID))」",
                                systemImage: "stop.circle.fill"
                            )
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .mini))
                    }
                }
            }
        }
        .padding(10)
        .background(Color.accentColor.opacity(0.06), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(Color.accentColor.opacity(0.24), lineWidth: 0.85)
        )
    }

    private func activeTaskRow(task: AgentTaskTimingRecord, now: Date) -> some View {
        let elapsed = task.elapsedSeconds(at: now)
        let durationStr = task.status.isActive
            ? TaskDurationFormatter.liveString(seconds: elapsed)
            : TaskDurationFormatter.finalString(seconds: elapsed)
        let tint = AppTheme.agentTint(for: task.agentID, isOrchestrator: vm.agentIsOrchestrator(for: task.agentID))

        return Button {
            onJumpToConversation(task.conversationID, task.conversationType)
        } label: {
            HStack(spacing: 8) {
                Image(systemName: task.agentAvatar.isEmpty ? "brain.head.profile" : task.agentAvatar)
                    .font(.caption)
                    .foregroundStyle(tint)
                    .frame(width: 22, height: 22)
                    .background(tint.opacity(0.14), in: Circle())

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 5) {
                        Text(task.agentName)
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                        Text("· \(task.conversationTitle)")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }

                    HStack(spacing: 5) {
                        if task.status == .awaitingApproval {
                            Text("等待您批准确认")
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.orange)
                        } else if task.status.isActive {
                            Text(task.currentActivity ?? "正在生成回复…")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        } else {
                            Text(task.status.displayLabel)
                                .font(.caption2)
                                .foregroundStyle(task.status == .completed ? .green : .red)
                        }
                    }
                }

                Spacer(minLength: 4)

                VStack(alignment: .trailing, spacing: 2) {
                    Text(durationStr)
                        .font(.caption.weight(.semibold).monospacedDigit())
                        .contentTransition(.numericText())
                        .foregroundStyle(task.status == .awaitingApproval ? .orange : (task.status.isActive ? Color.accentColor : Color.secondary))
                    if task.outputChars > 0 && task.status.isActive {
                        Text("\(task.outputChars) 字")
                            .font(.system(size: 9).monospacedDigit())
                            .contentTransition(.numericText())
                            .foregroundStyle(.tertiary)
                    }
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: tint,
                cornerRadius: AppTheme.Radius.md,
                baseFill: Color(nsColor: .controlBackgroundColor).opacity(0.85)
            )
        )
    }

    private var idleStatusCard: some View {
        HStack(spacing: 10) {
            Image(systemName: "checkmark.seal.fill")
                .font(.title3)
                .foregroundStyle(.green)
            VStack(alignment: .leading, spacing: 2) {
                Text("当前无进行中的 Agent 任务")
                    .font(.callout.weight(.medium))
                Text("发送新消息后，此处与顶部导航栏将实时显示处理进度与耗时")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
            Spacer()
        }
        .padding(10)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
    }

    private var recentCompletionsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("最近完成记录")
                    .font(.caption.bold())
                    .foregroundStyle(.secondary)
                Spacer()
                if !notificationService.recentCompletions.isEmpty {
                    Button("清空") {
                        notificationService.clearHistory()
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: .secondary, horizontalPadding: 6, verticalPadding: 2))
                    .font(.caption2)
                }
            }

            if notificationService.recentCompletions.isEmpty {
                Text("暂无任务完成记录")
                    .font(.caption)
                    .foregroundStyle(.tertiary)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, 12)
            } else {
                VStack(spacing: 6) {
                    ForEach(notificationService.recentCompletions.prefix(6)) { item in
                        Button {
                            onJumpToConversation(item.conversationID, item.conversationType)
                        } label: {
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: item.succeeded ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                                    .font(.caption)
                                    .foregroundStyle(item.succeeded ? .green : .red)
                                    .padding(.top, 2)

                                VStack(alignment: .leading, spacing: 2) {
                                    HStack {
                                        Text(item.conversationTitle)
                                            .font(.caption.weight(.medium))
                                            .foregroundStyle(.primary)
                                            .lineLimit(1)
                                        Spacer(minLength: 4)
                                        Text(TaskDurationFormatter.finalString(seconds: item.totalDurationSeconds))
                                            .font(.caption2.weight(.semibold).monospacedDigit())
                                            .foregroundStyle(.secondary)
                                    }
                                    HStack {
                                        Text(item.agentNames.joined(separator: "、"))
                                            .font(.caption2)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                        Spacer(minLength: 4)
                                        Text(Self.clockFormatter.string(from: item.completedAt))
                                            .font(.caption2.monospacedDigit())
                                            .foregroundStyle(.tertiary)
                                    }
                                }
                            }
                            .padding(.horizontal, 9)
                            .padding(.vertical, 6)
                        }
                        .buttonStyle(
                            InteractiveCardButtonStyle(
                                tint: item.succeeded ? .accentColor : .red,
                                cornerRadius: AppTheme.Radius.md,
                                baseFill: AppTheme.subtleFill
                            )
                        )
                    }
                }
            }
        }
    }

    private var notificationFooterBar: some View {
        VStack(spacing: 8) {
            HStack(spacing: 10) {
                Toggle("消息提示", isOn: $notificationService.preferences.completionNotificationEnabled)
                    .toggleStyle(.checkbox)
                    .font(.caption)

                Toggle("完成音效", isOn: $notificationService.preferences.completionSoundEnabled)
                    .toggleStyle(.checkbox)
                    .font(.caption)

                Toggle("审批音效", isOn: $notificationService.preferences.approvalSoundEnabled)
                    .toggleStyle(.checkbox)
                    .font(.caption)

                Spacer(minLength: 0)
            }

            if notificationService.preferences.completionSoundEnabled {
                HStack(spacing: 8) {
                    Text("完成音")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .frame(width: 36, alignment: .leading)
                    Picker("", selection: $notificationService.preferences.completionSoundName) {
                        ForEach(NotificationSoundOption.all) { option in
                            Text(option.displayName).tag(option.id)
                        }
                    }
                    .labelsHidden()
                    .controlSize(.small)
                    .onChange(of: notificationService.preferences.completionSoundName) { _, newVal in
                        notificationService.previewSound(named: newVal)
                    }
                    Button {
                        notificationService.previewSound()
                    } label: {
                        Image(systemName: "play.fill")
                            .font(.caption2)
                    }
                    .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, hoverTint: .accentColor, size: 24))
                    .help("试听任务完成提示音")
                }
            }

            if notificationService.preferences.approvalSoundEnabled {
                HStack(spacing: 8) {
                    Text("审批音")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .frame(width: 36, alignment: .leading)
                    Picker("", selection: $notificationService.preferences.approvalSoundName) {
                        ForEach(NotificationSoundOption.all) { option in
                            Text(option.displayName).tag(option.id)
                        }
                    }
                    .labelsHidden()
                    .controlSize(.small)
                    .onChange(of: notificationService.preferences.approvalSoundName) { _, newVal in
                        notificationService.previewApprovalSound(named: newVal)
                    }
                    Button {
                        notificationService.previewApprovalSound()
                    } label: {
                        Image(systemName: "play.fill")
                            .font(.caption2)
                    }
                    .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, hoverTint: .accentColor, size: 24))
                    .help("试听操作审批提示音")
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.45))
    }

    private var connectionDotColor: Color {
        switch sidecar.state {
        case .running: return wsClient.isConnected ? .green : .orange
        case .starting: return .yellow
        case .stopped: return .gray
        case .failed: return .red
        }
    }

    private var connectionSummary: String {
        switch sidecar.state {
        case .running(let port, _):
            return wsClient.isConnected ? "服务就绪 (:\(port))" : "正在重连 WebSocket…"
        case .starting:
            return "正在启动本地服务…"
        case .stopped:
            return "本地服务未启动"
        case .failed(let msg):
            return msg
        }
    }

    private static let clockFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "HH:mm:ss"
        return f
    }()
}
