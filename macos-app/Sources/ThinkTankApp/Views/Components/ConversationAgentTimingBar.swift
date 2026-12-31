import SwiftUI

/// Compact real-time bar pinned directly above each conversation showing every agent's
/// live task processing time (or latest completed duration & ready state when idle).
struct ConversationAgentTimingBar: View {
    let conversation: ConversationModel
    let items: [ConversationAgentTimingItem]
    let activeRoundSummary: (completed: Int, total: Int, earliestStart: Date, isActive: Bool)?
    let onTapAgentMessage: (String) -> Void

    private var hasActiveAgent: Bool {
        items.contains(where: \.isActive)
    }

    var body: some View {
        Group {
            if hasActiveAgent {
                TimelineView(.periodic(from: .now, by: 0.25)) { context in
                    barContent(now: context.date)
                }
            } else {
                barContent(now: Date())
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 6)
        .background(
            hasActiveAgent
                ? Color.accentColor.opacity(0.045)
                : Color(nsColor: .controlBackgroundColor).opacity(0.45)
        )
    }

    private func barContent(now: Date) -> some View {
        HStack(spacing: 10) {
            HStack(spacing: 5) {
                if hasActiveAgent {
                    RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .accentColor)
                } else {
                    Image(systemName: "timer")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
                Text(hasActiveAgent ? "实时耗时" : "处理耗时")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(hasActiveAgent ? Color.accentColor : Color.secondary)
            }
            .fixedSize(horizontal: true, vertical: false)

            if items.isEmpty {
                Text("发送消息后将实时展示各 Agent 任务处理耗时")
                    .font(.caption)
                    .foregroundStyle(.tertiary)
                    .lineLimit(1)
                Spacer(minLength: 4)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(items) { item in
                            AgentTimingChipView(
                                item: item,
                                now: now,
                                isGroup: conversation.isGroup,
                                onTap: {
                                    if let msgID = item.latestRecord?.messageID, !msgID.isEmpty {
                                        onTapAgentMessage(msgID)
                                    }
                                }
                            )
                        }
                    }
                    .padding(.vertical, 1)
                }
            }

            if let round = activeRoundSummary, round.total > 1 {
                roundSummaryPill(round: round, now: now)
                    .fixedSize(horizontal: true, vertical: false)
            } else if !conversation.isGroup,
                      let single = items.first,
                      single.completedRunCount > 1,
                      let avg = single.averageDurationSeconds {
                Text("共 \(single.completedRunCount) 次 · 均 \(TaskDurationFormatter.finalString(seconds: avg))")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.tertiary)
                    .fixedSize(horizontal: true, vertical: false)
            }
        }
    }

    private func roundSummaryPill(
        round: (completed: Int, total: Int, earliestStart: Date, isActive: Bool),
        now: Date
    ) -> some View {
        let elapsed = max(0, now.timeIntervalSince(round.earliestStart))
        let text: String
        if round.isActive {
            text = "\(round.completed)/\(round.total) · 总 \(TaskDurationFormatter.liveString(seconds: elapsed))"
        } else {
            text = "本轮 \(round.completed)/\(round.total)"
        }
        return HStack(spacing: 4) {
            Image(systemName: round.isActive ? "bolt.horizontal.circle.fill" : "checkmark.circle.fill")
                .font(.system(size: 10))
                .foregroundStyle(round.isActive ? Color.accentColor : Color.green)
            Text(text)
                .font(.caption2.weight(.medium).monospacedDigit())
                .contentTransition(.numericText())
                .foregroundStyle(round.isActive ? Color.primary : Color.secondary)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 3)
        .background(
            Capsule().fill(round.isActive ? Color.accentColor.opacity(0.11) : AppTheme.subtleFill)
        )
        .overlay(
            Capsule().strokeBorder(
                round.isActive ? Color.accentColor.opacity(0.32) : AppTheme.subtleBorder,
                lineWidth: 0.75
            )
        )
    }
}

private struct AgentTimingChipView: View {
    let item: ConversationAgentTimingItem
    let now: Date
    let isGroup: Bool
    let onTap: () -> Void

    private var agentTint: Color {
        AppTheme.agentTint(for: item.agentID, isOrchestrator: item.isOrchestrator)
    }

    private var statusColor: Color {
        guard let rec = item.latestRecord else { return .secondary }
        switch rec.status {
        case .running, .pending:
            return isGroup ? agentTint : Color.accentColor
        case .awaitingApproval:
            return .orange
        case .completed:
            return .green
        case .timedOut:
            return .orange
        case .failed:
            return .red
        case .canceled:
            return .orange
        case .inputRequired:
            return .blue
        }
    }

    private var timeLabel: String {
        guard let rec = item.latestRecord else { return "待命" }
        if rec.status == .pending {
            return "等待中"
        }
        let sec = rec.elapsedSeconds(at: now)
        if rec.status.isActive {
            return TaskDurationFormatter.liveString(seconds: sec)
        }
        return TaskDurationFormatter.finalString(seconds: sec)
    }

    private var tooltipText: String {
        guard let rec = item.latestRecord else {
            return "\(item.agentName)：待命，等待任务派发"
        }
        var lines = [
            "\(item.agentName) · \(rec.status.displayLabel)",
            "本次耗时：\(timeLabel)"
        ]
        if let act = rec.currentActivity, !act.isEmpty, rec.status.isActive {
            lines.append("当前进度：\(act)")
        }
        if rec.toolStepCount > 0 {
            lines.append("工具步骤：\(rec.completedToolSteps)/\(rec.toolStepCount)")
        }
        if item.completedRunCount > 1, let avg = item.averageDurationSeconds {
            lines.append("历史统计：已完成 \(item.completedRunCount) 次，平均 \(TaskDurationFormatter.finalString(seconds: avg))")
        }
        if !rec.messageID.isEmpty {
            lines.append("点击定位到该 Agent 最新回复")
        }
        return lines.joined(separator: "\n")
    }

    var body: some View {
        let isActive = item.isActive
        let hasTarget = !(item.latestRecord?.messageID ?? "").isEmpty

        Button {
            if hasTarget {
                onTap()
            }
        } label: {
            HStack(spacing: 5) {
                statusLeadingIcon

                Image(systemName: item.agentAvatar.isEmpty ? "brain.head.profile" : item.agentAvatar)
                    .font(.system(size: 10))
                    .foregroundStyle(agentTint)
                    .accessibilityHidden(true)

                Text(item.agentName)
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(.primary)
                    .lineLimit(1)

                if let rec = item.latestRecord, rec.status == .awaitingApproval {
                    Text("待批")
                        .font(.system(size: 9, weight: .bold))
                        .foregroundStyle(.orange)
                }

                Text(timeLabel)
                    .font(.caption2.weight(isActive ? .semibold : .regular).monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(isActive ? statusColor : (item.latestRecord == nil ? Color.secondary : Color.primary))

                if let rec = item.latestRecord,
                   rec.status.isActive,
                   let act = rec.currentActivity,
                   !act.isEmpty,
                   act != "思考中…",
                   act != "正在输出…" {
                    Text("· \(act)")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .frame(maxWidth: 110, alignment: .leading)
                }
            }
        }
        .buttonStyle(
            InteractivePillButtonStyle(
                tint: isActive ? statusColor : agentTint,
                isEmphasized: isActive,
                horizontalPadding: 8,
                verticalPadding: 3,
                isInteractive: hasTarget
            )
        )
        .help(tooltipText)
        .accessibilityLabel("\(item.agentName)，\(item.latestRecord?.status.displayLabel ?? "待命")，耗时 \(timeLabel)")
    }

    @ViewBuilder
    private var statusLeadingIcon: some View {
        if let rec = item.latestRecord {
            switch rec.status {
            case .running:
                Circle()
                    .fill(statusColor)
                    .frame(width: 6, height: 6)
            case .pending:
                Image(systemName: "clock")
                    .font(.system(size: 9))
                    .foregroundStyle(.secondary)
            case .awaitingApproval:
                Image(systemName: "hand.raised.fill")
                    .font(.system(size: 9))
                    .foregroundStyle(.orange)
            case .completed:
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(.green)
            case .timedOut:
                Image(systemName: "clock.badge.exclamationmark")
                    .font(.system(size: 10))
                    .foregroundStyle(.orange)
            case .failed:
                Image(systemName: "exclamationmark.circle.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(.red)
            case .canceled:
                Image(systemName: "stop.circle.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(.orange)
            case .inputRequired:
                Image(systemName: "questionmark.circle.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(.blue)
            }
        } else {
            Circle()
                .fill(Color.secondary.opacity(0.4))
                .frame(width: 5, height: 5)
        }
    }
}

/// Live ticking elapsed time badge for an actively processing agent message bubble.
struct LiveMessageElapsedBadge: View {
    let startedAt: Date
    let accentColor: Color

    var body: some View {
        TimelineView(.periodic(from: .now, by: 0.25)) { context in
            let elapsed = max(0, context.date.timeIntervalSince(startedAt))
            HStack(spacing: 3) {
                Image(systemName: "timer")
                    .font(.system(size: 9, weight: .medium))
                Text(TaskDurationFormatter.liveString(seconds: elapsed))
                    .font(.caption2.weight(.medium).monospacedDigit())
                    .contentTransition(.numericText())
            }
            .foregroundStyle(accentColor)
        }
    }
}
