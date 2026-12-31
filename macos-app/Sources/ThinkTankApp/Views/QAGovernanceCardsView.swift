import SwiftUI

struct QAGovernanceEventsView: View {
    let events: [QAGovernanceEventModel]
    var workingDir: String? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(events) { ev in
                governanceCard(ev)
            }
        }
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
    }

    @ViewBuilder
    private func governanceCard(_ ev: QAGovernanceEventModel) -> some View {
        let style = cardStyle(for: ev.eventType)
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 7) {
                Image(systemName: style.icon)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(style.color)
                    .accessibilityHidden(true)
                Text(style.title)
                    .font(.caption.bold())
                    .foregroundStyle(style.color)
                if !ev.runID.isEmpty {
                    Text(ev.runID)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                }
                if let stageIdx = ev.stageIndex {
                    StatusPill(text: "阶段 \(stageIdx)", color: style.color)
                }
                if let mode = ev.mode, !mode.isEmpty {
                    StatusPill(text: mode == "sequential" ? "串行隔离" : "并行隔离", color: .secondary)
                }
                Spacer(minLength: 4)
                if let confirmed = ev.confirmedDefects, let suspected = ev.suspectedAlerts {
                    HStack(spacing: 4) {
                        Text("确认缺陷 \(confirmed)")
                            .font(.caption.bold())
                            .foregroundStyle(.red)
                        Text("·")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Text("疑似告警 \(suspected)")
                            .font(.caption.bold())
                            .foregroundStyle(.orange)
                    }
                }
            }

            if let stageName = ev.stageName, !stageName.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: stageName, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(.primary)
            }

            if let reason = ev.reason, !reason.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: reason, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(ev.eventType == "scope_blocked" || ev.eventType == "circuit_breaker_tripped" ? .red : .secondary)
            } else if let summary = ev.summary, !summary.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: summary, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            if let cb = ev.circuitBreaker, cb.observedTotal > 0 || cb.tripped {
                HStack(spacing: 10) {
                    Label("5xx: \(cb.observed5xx)/\(cb.observedTotal) (\(String(format: "%.1f%%", cb.observed5xxRate * 100)))", systemImage: "waveform.path.ecg")
                    if cb.canceledTasksCount > 0 {
                        Label("已发送取消指令: \(cb.canceledTasksCount)", systemImage: "bolt.slash.fill")
                            .foregroundStyle(.red)
                    }
                }
                .font(.caption)
                .foregroundStyle(.secondary)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(style.color.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(style.color.opacity(0.35), lineWidth: 1)
        )
    }

    private func cardStyle(for eventType: String) -> (title: String, icon: String, color: Color) {
        switch eventType {
        case "scope_blocked":
            return ("白名单拦截", "shield.slash.fill", .red)
        case "circuit_breaker_tripped":
            return ("5xx 全局熔断触发", "bolt.trianglebadge.exclamationmark.fill", .red)
        case "run_started":
            return ("分阶段隔离编排启动", "layers.fill", .purple)
        case "stage_started":
            return ("隔离阶段开始", "arrow.triangle.branch", .indigo)
        case "stage_completed":
            return ("隔离阶段完成", "checkmark.seal.fill", .teal)
        case "run_completed":
            return ("治理编排完成", "checkmark.shield.fill", .green)
        default:
            return ("QA 治理事件", "shield.lefthalf.filled", .blue)
        }
    }
}

@MainActor
final class QAFindingCardUIState: ObservableObject {
    @Published var isExpanded: Bool = false
}

struct QAFindingCardView: View {
    let finding: QAFindingModel
    var workingDir: String? = nil
    @StateObject private var ui = QAFindingCardUIState()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var accentColor: Color {
        finding.isConfirmedDefect ? .red : .orange
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: finding.isConfirmedDefect ? "checkmark.shield.fill" : "exclamationmark.triangle.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(accentColor)
                    .frame(width: 24, height: 24)
                    .background(accentColor.opacity(0.14), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        StatusPill(text: finding.isConfirmedDefect ? "确认缺陷" : "疑似告警", color: accentColor)
                        StatusPill(text: finding.severity, color: severityColor)

                        if let agentName = finding.agentName, !agentName.isEmpty {
                            Text(agentName)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if let skill = finding.skill, !skill.isEmpty {
                            Text(skill)
                                .font(.system(.caption, design: .monospaced))
                                .foregroundStyle(.indigo)
                        }
                    }

                    Text(finding.title)
                        .font(.callout.weight(.semibold))
                        .foregroundStyle(.primary)
                }

                Spacer(minLength: 6)

                Button {
                    withAnimation(AppTheme.Motion.state(reduceMotion: reduceMotion)) {
                        ui.isExpanded.toggle()
                    }
                } label: {
                    HStack(spacing: 4) {
                        Text("证据 \(finding.evidence.count)")
                            .font(.caption)
                        Image(systemName: "chevron.down")
                            .font(.caption2.weight(.semibold))
                            .rotationEffect(.degrees(ui.isExpanded ? 180 : 0))
                    }
                }
                .buttonStyle(InteractiveGhostButtonStyle(tint: accentColor, horizontalPadding: 7, verticalPadding: 3))
                .accessibilityLabel(ui.isExpanded ? "收起证据列表（共 \(finding.evidence.count) 条）" : "展开证据列表（共 \(finding.evidence.count) 条）")
            }

            if !finding.description.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: finding.description, workingDir: workingDir))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(ui.isExpanded ? nil : 2)
            }

            if let downgrade = finding.downgradeReason, !downgrade.isEmpty {
                HStack(alignment: .top, spacing: 5) {
                    Image(systemName: "info.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.orange)
                        .accessibilityHidden(true)
                    Text(downgrade)
                        .font(.caption)
                        .foregroundStyle(.orange)
                }
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            }

            if ui.isExpanded {
                VStack(alignment: .leading, spacing: 6) {
                    if finding.evidence.isEmpty {
                        Text("未附带任何证据项")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else {
                        ForEach(Array(finding.evidence.enumerated()), id: \.offset) { _, ev in
                            evidenceItemView(ev)
                        }
                    }

                    if let rec = finding.recommendation, !rec.isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("修复建议")
                                .font(.caption.bold())
                                .foregroundStyle(.secondary)
                            Text(MessageRenderCache.shared.linkifiedPlainText(for: rec, workingDir: workingDir))
                                .font(.caption)
                                .textSelection(.enabled)
                        }
                    }
                }
            }
        }
        .padding(11)
        .frame(maxWidth: AppTheme.Layout.cardMaxWidth, alignment: .leading)
        .background(accentColor.opacity(0.06), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(accentColor.opacity(0.35), lineWidth: 1)
        )
    }

    private func evidenceItemView(_ ev: EvidenceItemModel) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Image(systemName: ev.verified ? "checkmark.circle.fill" : "xmark.circle.fill")
                    .font(.caption)
                    .foregroundStyle(ev.verified ? .green : .orange)
                    .accessibilityHidden(true)
                Text(ev.type)
                    .font(.system(.caption, design: .monospaced).bold())
                if let title = ev.title, !title.isEmpty {
                    Text(title)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Text(ev.verified ? "已核验" : "未通过")
                    .font(.caption.bold())
                    .foregroundStyle(ev.verified ? .green : .orange)
            }

            if let note = ev.verifyNote, !note.isEmpty {
                Text(note)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            if let path = ev.artifactPath, !path.isEmpty {
                (Text("证据文件：") + Text(MessageRenderCache.shared.linkifiedArtifactPath(path, workingDir: workingDir)))
                    .font(.system(size: 11.5, design: .monospaced))
                    .textSelection(.enabled)
            }
            if let eid = ev.toolExecutionID, !eid.isEmpty {
                Text("工具执行 ID：\(eid)")
                    .font(.system(size: 11.5, design: .monospaced))
                    .textSelection(.enabled)
            }
            if let req = ev.httpRequest, !req.isEmpty {
                (Text("请求：") + Text(MessageRenderCache.shared.linkifiedPlainText(for: req, workingDir: workingDir)))
                    .font(.system(size: 11.5, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(3)
            }
            if let resp = ev.httpResponse, !resp.isEmpty {
                (Text("响应：") + Text(MessageRenderCache.shared.linkifiedPlainText(for: resp, workingDir: workingDir)))
                    .font(.system(size: 11.5, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(3)
            }
            if let script = ev.reproScript, !script.isEmpty {
                (Text("复现脚本：") + Text(MessageRenderCache.shared.linkifiedPlainText(for: script, workingDir: workingDir)))
                    .font(.system(size: 11.5, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(4)
            }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.codeSurface.opacity(0.85), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
    }

    private var severityColor: Color {
        switch finding.severity.uppercased() {
        case "P0": return .red
        case "P1": return .orange
        case "P2": return .blue
        default: return .secondary
        }
    }
}
