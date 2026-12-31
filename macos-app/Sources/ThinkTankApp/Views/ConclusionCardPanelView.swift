import AppKit
import SwiftUI
import UniformTypeIdentifiers

// MARK: - Formatting Helpers

private enum ConclusionCardFormatting {
    static func formatDate(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        var date = iso.date(from: trimmed)
        if date == nil {
            iso.formatOptions = [.withInternetDateTime]
            date = iso.date(from: trimmed)
        }
        guard let parsed = date else { return trimmed }
        let out = DateFormatter()
        out.locale = Locale(identifier: "zh_CN")
        out.dateFormat = "yyyy-MM-dd HH:mm"
        return out.string(from: parsed)
    }

    static func formatDuration(_ ms: Int64) -> String {
        guard ms > 0 else { return "0s" }
        if ms < 1000 { return "\(ms)ms" }
        let totalSeconds = Double(ms) / 1000.0
        if totalSeconds < 60 {
            return String(format: "%.1fs", totalSeconds)
        }
        let minutes = Int(totalSeconds) / 60
        let seconds = Int(totalSeconds) % 60
        return "\(minutes)m\(String(format: "%02d", seconds))s"
    }

    static func formatTokens(_ tokens: Int64) -> String {
        if tokens >= 1_000_000 {
            return String(format: "%.1fM", Double(tokens) / 1_000_000.0)
        }
        if tokens >= 1_000 {
            return String(format: "%.1fk", Double(tokens) / 1_000.0)
        }
        return "\(tokens)"
    }

    static func statusLabel(_ status: String) -> String {
        switch status {
        case ConclusionCardModel.Status.generating: return "生成中"
        case ConclusionCardModel.Status.failed: return "生成失败"
        case ConclusionCardModel.Status.completed: return "已完成"
        default: return "已完成"
        }
    }

    static func statusColor(_ status: String) -> Color {
        switch status {
        case ConclusionCardModel.Status.generating: return .blue
        case ConclusionCardModel.Status.failed: return .red
        default: return .green
        }
    }

    static func priorityColor(_ priority: String) -> Color {
        switch priority {
        case "P0": return .red
        case "P1": return .orange
        default: return .secondary
        }
    }

    static func riskColor(_ risk: String) -> Color {
        switch risk {
        case "high": return .red
        case "low": return .green
        default: return .orange
        }
    }

    static func strengthColor(_ strength: String) -> Color {
        switch strength {
        case "verified": return .green
        case "observed": return .blue
        default: return .orange
        }
    }

    static func confidenceColor(_ level: String) -> Color {
        switch level {
        case "high": return .green
        case "medium": return .blue
        case "low": return .orange
        default: return .secondary
        }
    }
}

// MARK: - Panel UI State

@MainActor
final class ConclusionCardPanelUIState: ObservableObject {
    @Published var lastCopiedCardID: String?
}

// MARK: - Citation Badge Components

private struct CitationChipView: View {
    let citation: CitationRefModel
    let token: String
    let onTap: () -> Void

    private var tint: Color { citation.verified ? .green : .orange }

    var body: some View {
        Button(action: onTap) {
            HStack(spacing: 3) {
                Image(systemName: citation.verified ? "checkmark.seal.fill" : "exclamationmark.triangle.fill")
                    .font(.system(size: 9.5, weight: .semibold))
                Text(token)
                    .font(.caption2.weight(.semibold).monospacedDigit())
            }
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(tint.opacity(0.13), in: Capsule())
            .overlay(Capsule().strokeBorder(tint.opacity(0.28), lineWidth: 0.8))
            .foregroundStyle(tint)
        }
        .buttonStyle(.plain)
        .help(citationTooltip)
        .accessibilityLabel("引用 \(token)，\(citation.verificationLabel)，点击定位")
    }

    private var citationTooltip: String {
        var parts: [String] = ["[\(token)] \(citation.sourceLabel) · \(citation.verificationLabel)"]
        if let quote = citation.quote, !quote.isEmpty {
            parts.append("“\(quote)”")
        } else {
            parts.append(citation.targetLabel)
        }
        if let note = citation.verifyNote, !note.isEmpty {
            parts.append(note)
        }
        return parts.joined(separator: "｜")
    }
}

private struct CitationChipsRow: View {
    let card: ConclusionCardModel
    let citationIDs: [String]?
    let onTap: (CitationRefModel) -> Void

    private var resolved: [CitationRefModel?] {
        let ids = citationIDs ?? []
        var seen = Set<String>()
        let index = card.citationByID
        var result: [CitationRefModel?] = []
        for raw in ids {
            let key = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, seen.insert(key).inserted else { continue }
            result.append(index[key])
        }
        return result
    }

    var body: some View {
        let items = resolved
        if !items.isEmpty {
            HStack(spacing: 5) {
                ForEach(Array(items.enumerated()), id: \.offset) { idx, cite in
                    if let cite {
                        CitationChipView(
                            citation: cite,
                            token: "C\(card.citations.firstIndex(where: { $0.citeID == cite.citeID }).map { $0 + 1 } ?? idx + 1)",
                            onTap: { onTap(cite) }
                        )
                    } else {
                        HStack(spacing: 3) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.system(size: 9.5, weight: .semibold))
                            Text("未解析引用")
                                .font(.caption2.weight(.semibold))
                        }
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.orange.opacity(0.13), in: Capsule())
                        .foregroundStyle(.orange)
                        .help("后端返回了未知的 citation_id，无法解析到引用清单")
                    }
                }
            }
        }
    }
}

// MARK: - Section Container

private struct CardSectionContainer<Content: View>: View {
    let icon: String
    let title: String
    let count: Int?
    let tint: Color
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 7) {
                Image(systemName: icon)
                    .font(.callout.weight(.semibold))
                    .foregroundStyle(tint)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.headline)
                if let count {
                    Text("\(count)")
                        .font(.caption.weight(.semibold).monospacedDigit())
                        .padding(.horizontal, 6)
                        .padding(.vertical, 1)
                        .background(tint.opacity(0.12), in: Capsule())
                        .foregroundStyle(tint)
                }
                Spacer()
            }
            content()
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.card))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.card)
                .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
        )
    }
}

private struct EmptySectionHint: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.caption)
            .foregroundStyle(.secondary)
            .padding(.vertical, 4)
    }
}

// MARK: - Main Panel View

struct ConclusionCardPanelView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = ConclusionCardPanelUIState()

    private var conversationID: String? {
        vm.currentConversation?.id
    }

    private var cards: [ConclusionCardModel] {
        guard let conversationID else { return [] }
        return vm.conclusionCards(for: conversationID)
    }

    private var activeCard: ConclusionCardModel? {
        vm.activeConclusionCard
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
        .frame(minWidth: 880, idealWidth: 1000, maxWidth: 1220, minHeight: 620, idealHeight: 780, maxHeight: 940)
        .background(Color(nsColor: .windowBackgroundColor))
    }

    // MARK: Header

    private var headerBar: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 10) {
                Image(systemName: "doc.text.magnifyingglass")
                    .font(.title2)
                    .foregroundStyle(.tint)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text("结构化结论卡")
                            .font(.title3.bold())
                        if let card = activeCard {
                            StatusPill(
                                text: "V\(card.version) · \(ConclusionCardFormatting.statusLabel(card.status))",
                                color: ConclusionCardFormatting.statusColor(card.status)
                            )
                            if card.isCompleted {
                                StatusPill(
                                    text: card.confidenceLabel,
                                    color: ConclusionCardFormatting.confidenceColor(card.confidenceLevel)
                                )
                            }
                        }
                    }
                    Text(vm.currentConversation.map { "「\($0.title)」· 专家观点汇总与服务端引用核验" } ?? "结论卡工作台")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 8)
                if vm.isLoadingConclusionCards {
                    HStack(spacing: 5) {
                        RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .accentColor)
                        Text("加载中…")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Button("关闭") {
                    vm.closeConclusionCardPanel()
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }

            actionBar
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    private var actionBar: some View {
        HStack(spacing: 8) {
            if cards.count > 1 {
                Picker("历史版本", selection: Binding(
                    get: { activeCard?.id ?? "" },
                    set: { newID in
                        if let picked = cards.first(where: { $0.id == newID }) {
                            vm.selectConclusionCard(picked)
                        }
                    }
                )) {
                    ForEach(cards) { card in
                        Text("V\(card.version) · \(ConclusionCardFormatting.statusLabel(card.status))")
                            .tag(card.id)
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
                .frame(width: 132)
                .controlSize(.small)
                .help("切换历史版本结论卡")
            } else if let card = activeCard {
                Text("V\(card.version)")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 3)
                    .background(AppTheme.subtleFill, in: Capsule())
            }

            Spacer(minLength: 6)

            AsyncActionButton(
                isLoading: vm.isGeneratingConclusionCard,
                loadingTitle: "生成中…",
                spinnerTint: .white,
                isDisabled: vm.isGeneratingConclusionCard || activeCard?.isGenerating == true
            ) {
                Task {
                    await vm.generateConclusionCard(scope: "latest_round", runAsync: true)
                }
            } label: {
                Label(activeCard == nil ? "生成结论卡" : "重新生成", systemImage: "sparkles")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            .help("基于最新一轮群聊研讨生成结构化结论卡")

            Button {
                copyMarkdown()
            } label: {
                Label("复制 Markdown", systemImage: ui.lastCopiedCardID == activeCard?.id ? "checkmark" : "doc.on.doc")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .disabled(activeCard == nil || activeCard?.isGenerating == true)
            .help("复制 Markdown 格式结论卡到剪贴板")

            Menu {
                Button {
                    exportCard(format: "markdown")
                } label: {
                    Label("导出 Markdown (.md)", systemImage: "doc.plaintext")
                }
                Button {
                    exportCard(format: "json")
                } label: {
                    Label("导出 JSON (.json)", systemImage: "curlybraces")
                }
                Button {
                    exportCard(format: "html")
                } label: {
                    Label("导出 HTML 简报 (.html)", systemImage: "globe")
                }
            } label: {
                Label(vm.isExportingConclusionCard ? "导出中…" : "导出", systemImage: "square.and.arrow.up")
            }
            .menuStyle(.borderedButton)
            .controlSize(.small)
            .fixedSize()
            .disabled(activeCard == nil || activeCard?.isGenerating == true || vm.isExportingConclusionCard)
            .help("导出结论卡为本地文件")

            AsyncActionButton(
                isLoading: vm.isPromotingConclusionCard,
                loadingTitle: "写入中…",
                spinnerTint: .white,
                isDisabled: vm.isPromotingConclusionCard || activeCard == nil || activeCard?.isGenerating == true
            ) {
                promoteToMemories()
            } label: {
                Label("写入长期记忆", systemImage: "brain")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .help("将结论、行动项、待验证假设与执行摘要沉淀为长期记忆")

            Button {
                enterReplay()
            } label: {
                Label("过程回放", systemImage: "clock.arrow.circlepath")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .disabled(conversationID == nil)
            .help("查看结论卡对应范围的过程回放时间线")
        }
        .controlSize(.small)
    }

    // MARK: Content

    @ViewBuilder
    private var contentArea: some View {
        if activeCard == nil {
            if vm.isLoadingConclusionCards {
                VStack(spacing: 10) {
                    RotatingArcSpinner(size: 20, lineWidth: 2.2, tint: .accentColor)
                    Text("正在加载结论卡…")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                emptyStateView
            }
        } else if let card = activeCard {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    cardMetaBar(card)
                    if card.isGenerating {
                        generatingNotice(card)
                    } else if card.isFailed {
                        failedNotice(card)
                    }
                    if !card.executiveSummary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        executiveSummarySection(card)
                    }
                    conclusionsSection(card)
                    divergencesSection(card)
                    evidencesSection(card)
                    hypothesesSection(card)
                    actionItemsSection(card)
                    footerMeta(card)
                }
                .padding(16)
            }
        }
    }

    private var emptyStateView: some View {
        VStack(spacing: 12) {
            Image(systemName: "doc.text.magnifyingglass")
                .font(.system(size: 40, weight: .light))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text("尚未生成结论卡")
                .font(.headline)
            Text("结束一轮群聊研讨后，可一键汇总专家共识、分歧、证据、待验证假设与行动项，并自动完成服务端引用核验。")
                .font(.caption)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 420)
            Button {
                Task {
                    await vm.generateConclusionCard(scope: "latest_round", runAsync: true)
                }
            } label: {
                Label("生成本轮结论卡", systemImage: "sparkles")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
            .disabled(vm.isGeneratingConclusionCard || vm.messages.isEmpty)
            if vm.messages.isEmpty {
                Text("当前会话暂无可汇总的对话消息")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .padding(32)
    }

    private func cardMetaBar(_ card: ConclusionCardModel) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(card.displayTitle)
                    .font(.title2.bold())
                    .textSelection(.enabled)
                Spacer(minLength: 8)
                if let model = card.modelUsed, !model.isEmpty {
                    StatusPill(
                        text: model == "deterministic" ? "规则抽取" : model,
                        color: .secondary
                    )
                }
            }
            HStack(spacing: 14) {
                metaStat(icon: "person.2.fill", text: "\(card.metrics.participatingAgents) 位专家")
                metaStat(icon: "text.bubble.fill", text: "\(card.metrics.messageCount) 条消息")
                metaStat(icon: "wrench.and.screwdriver.fill", text: "\(card.metrics.toolCallCount) 次工具调用")
                metaStat(icon: "clock.fill", text: ConclusionCardFormatting.formatDuration(card.metrics.totalDurationMS))
                metaStat(icon: "number", text: "\(ConclusionCardFormatting.formatTokens(card.metrics.totalTokens)) tokens")
                Spacer(minLength: 0)
            }
            .font(.caption)
            .foregroundStyle(.secondary)

            HStack(spacing: 12) {
                HStack(spacing: 4) {
                    Image(systemName: "checkmark.seal.fill")
                        .foregroundStyle(.green)
                    Text("已核验 \(card.verifiedCitationCount)")
                        .foregroundStyle(.green)
                }
                HStack(spacing: 4) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.orange)
                    Text("未核验 \(card.unverifiedCitationCount)")
                        .foregroundStyle(.orange)
                }
                Text("绿标 = 服务端确定性核验通过；琥珀标 = 未核验 / 推测，请谨慎采信")
                    .foregroundStyle(.secondary)
                Spacer(minLength: 0)
                if !card.createdAt.isEmpty {
                    Text("生成于 \(ConclusionCardFormatting.formatDate(card.createdAt))")
                        .foregroundStyle(.secondary)
                }
            }
            .font(.caption2)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
    }

    private func metaStat(icon: String, text: String) -> some View {
        HStack(spacing: 4) {
            Image(systemName: icon)
                .font(.system(size: 10))
            Text(text)
                .monospacedDigit()
        }
    }

    private func generatingNotice(_ card: ConclusionCardModel) -> some View {
        HStack(spacing: 10) {
            RotatingArcSpinner(size: 16, lineWidth: 2, tint: .blue)
            VStack(alignment: .leading, spacing: 2) {
                Text("正在生成结论卡 V\(card.version)…")
                    .font(.callout.weight(.semibold))
                Text("正在综合专家观点、抽取行动项与待验证假设，并对每条引用执行服务端溯源核验。完成后将自动刷新。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer()
        }
        .padding(12)
        .background(Color.blue.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
    }

    private func failedNotice(_ card: ConclusionCardModel) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "xmark.octagon.fill")
                .foregroundStyle(.red)
            VStack(alignment: .leading, spacing: 3) {
                Text("结论卡生成失败")
                    .font(.callout.weight(.semibold))
                Text(card.errorMessage?.isEmpty == false ? (card.errorMessage ?? "") : "未知错误，请重试")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
            Spacer()
            Button("重试") {
                Task { await vm.generateConclusionCard(scope: "latest_round", runAsync: true) }
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .disabled(vm.isGeneratingConclusionCard)
        }
        .padding(12)
        .background(Color.red.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
    }

    private func executiveSummarySection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "text.alignleft", title: "执行摘要", count: nil, tint: .accentColor) {
            Text(card.executiveSummary)
                .font(.body)
                .lineSpacing(3)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // MARK: Section 1: Conclusions

    private func conclusionsSection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "checkmark.circle.fill", title: "核心结论", count: card.conclusions.count, tint: .green) {
            if card.conclusions.isEmpty {
                EmptySectionHint(text: card.isGenerating ? "结论生成中…" : "暂无已形成的核心结论")
            } else {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(Array(card.conclusions.enumerated()), id: \.offset) { idx, item in
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(alignment: .top, spacing: 8) {
                                Text("\(idx + 1)")
                                    .font(.caption.weight(.bold).monospacedDigit())
                                    .foregroundStyle(.green)
                                    .frame(width: 20, height: 20)
                                    .background(Color.green.opacity(0.13), in: Circle())
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(item.statement.isEmpty ? "（空结论）" : item.statement)
                                        .font(.callout.weight(.semibold))
                                        .textSelection(.enabled)
                                        .fixedSize(horizontal: false, vertical: true)
                                    if let rationale = item.rationale, !rationale.isEmpty {
                                        Text(rationale)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .textSelection(.enabled)
                                            .fixedSize(horizontal: false, vertical: true)
                                    }
                                    if let agents = item.consensusAgents, !agents.isEmpty {
                                        HStack(spacing: 4) {
                                            Image(systemName: "person.2")
                                                .font(.system(size: 9.5))
                                                .foregroundStyle(.secondary)
                                            Text("共识：\(agents.joined(separator: "、"))")
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                        }
                                    }
                                    CitationChipsRow(card: card, citationIDs: item.citationIDs) { cite in
                                        jump(cite)
                                    }
                                }
                                Spacer(minLength: 4)
                                if let conf = item.confidence, !conf.isEmpty {
                                    StatusPill(
                                        text: confidenceText(conf),
                                        color: ConclusionCardFormatting.confidenceColor(conf)
                                    )
                                }
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                }
            }
        }
    }

    private func confidenceText(_ level: String) -> String {
        switch level {
        case "high": return "高置信"
        case "medium": return "中置信"
        case "low": return "低置信"
        default: return level
        }
    }

    // MARK: Section 2: Divergences (side-by-side)

    private func divergencesSection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "arrow.left.arrow.right.circle.fill", title: "分歧对比", count: card.divergences.count, tint: .orange) {
            if card.divergences.isEmpty {
                EmptySectionHint(text: card.isGenerating ? "分歧分析中…" : "本轮未发现明显专家分歧")
            } else {
                VStack(alignment: .leading, spacing: 12) {
                    ForEach(card.divergences) { item in
                        VStack(alignment: .leading, spacing: 8) {
                            HStack(alignment: .top, spacing: 8) {
                                Text(item.topic.isEmpty ? "未命名分歧" : item.topic)
                                    .font(.callout.weight(.semibold))
                                    .textSelection(.enabled)
                                Spacer(minLength: 6)
                                StatusPill(text: item.resolutionLabel, color: divergenceColor(item.resolutionStatus))
                            }
                            if let positions = item.positions, !positions.isEmpty {
                                LazyVGrid(
                                    columns: [GridItem(.flexible(minimum: 200), spacing: 10), GridItem(.flexible(minimum: 200), spacing: 10)],
                                    alignment: .leading,
                                    spacing: 10
                                ) {
                                    ForEach(Array(positions.enumerated()), id: \.offset) { _, pos in
                                        divergencePositionCard(card: card, position: pos)
                                    }
                                }
                            } else {
                                EmptySectionHint(text: "暂无专家立场明细")
                            }
                            if let tiebreaker = item.suggestedTiebreaker, !tiebreaker.isEmpty {
                                HStack(alignment: .top, spacing: 6) {
                                    Image(systemName: "scalemass")
                                        .font(.caption)
                                        .foregroundStyle(.blue)
                                    Text("建议裁决方式：\(tiebreaker)")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .textSelection(.enabled)
                                }
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                }
            }
        }
    }

    private func divergenceColor(_ status: String) -> Color {
        switch status {
        case "deferred": return .orange
        case "conditional": return .blue
        default: return .red
        }
    }

    private func divergencePositionCard(card: ConclusionCardModel, position: DivergencePositionModel) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 5) {
                Image(systemName: "person.crop.circle.fill")
                    .font(.caption)
                    .foregroundStyle(.orange)
                Text(position.displayName)
                    .font(.caption.weight(.bold))
                Spacer(minLength: 0)
            }
            Text(position.stance.isEmpty ? "（未表态）" : position.stance)
                .font(.callout.weight(.semibold))
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if let argument = position.argument, !argument.isEmpty {
                Text(argument)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            CitationChipsRow(card: card, citationIDs: position.citationIDs) { cite in
                jump(cite)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.orange.opacity(0.06), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                .strokeBorder(Color.orange.opacity(0.18), lineWidth: 0.8)
        )
    }

    // MARK: Section 3: Evidences & citation ledger

    private func evidencesSection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "checkmark.shield.fill", title: "证据与核验", count: card.evidences.count, tint: .blue) {
            VStack(alignment: .leading, spacing: 10) {
                if card.evidences.isEmpty {
                    EmptySectionHint(text: card.isGenerating ? "证据抽取中…" : "暂无证据条目")
                } else {
                    ForEach(card.evidences) { item in
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(alignment: .top, spacing: 6) {
                                Image(systemName: item.verifiedByServer ? "checkmark.seal.fill" : "exclamationmark.triangle.fill")
                                    .font(.caption)
                                    .foregroundStyle(item.verifiedByServer ? .green : .orange)
                                Text(item.claim.isEmpty ? "（空证据）" : item.claim)
                                    .font(.callout)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .textSelection(.enabled)
                                Spacer(minLength: 4)
                                StatusPill(
                                    text: item.strengthLabel,
                                    color: ConclusionCardFormatting.strengthColor(item.strength)
                                )
                                StatusPill(
                                    text: item.verifiedByServer ? "服务端已核验" : "未通过核验",
                                    color: item.verifiedByServer ? .green : .orange
                                )
                            }
                            HStack(spacing: 8) {
                                if let kind = item.kind, !kind.isEmpty {
                                    Text("类型：\(kind)")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                                CitationChipsRow(card: card, citationIDs: item.citationIDs) { cite in
                                    jump(cite)
                                }
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                }

                if !card.citations.isEmpty {
                    Divider()
                    HStack(spacing: 6) {
                        Image(systemName: "link")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Text("引用溯源清单")
                            .font(.caption.weight(.semibold))
                        Text("共 \(card.citations.count) 条")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                        Spacer()
                        Text("点击绿标引用可跳转原文 / 工具执行")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(Array(card.citations.enumerated()), id: \.offset) { idx, cite in
                        citationLedgerRow(card: card, index: idx + 1, citation: cite)
                    }
                } else if !card.isGenerating {
                    EmptySectionHint(text: "没有可溯源的引用记录（所有结论均按推测标注）")
                }
            }
        }
    }

    private func citationLedgerRow(card: ConclusionCardModel, index: Int, citation: CitationRefModel) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                CitationChipView(
                    citation: citation,
                    token: "C\(index)",
                    onTap: { jump(citation) }
                )
                Text(citation.sourceLabel)
                    .font(.caption.weight(.semibold))
                Text("· \(citation.targetLabel)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                if let loc = citation.locationLabel {
                    Text(loc)
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 4)
                if citation.verified {
                    Text("已核验")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.green)
                } else {
                    Text("未核验")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(.orange)
                }
                if citation.canJumpToMessage || citation.canJumpToToolExecution {
                    Button("定位") {
                        jump(citation)
                    }
                    .buttonStyle(InteractiveGhostButtonStyle(tint: citation.verified ? .green : .orange, horizontalPadding: 7, verticalPadding: 2))
                    .font(.caption)
                    .help(citation.canJumpToToolExecution ? "在 Harness 审计日志中定位该工具执行" : "跳转到原消息并高亮引文")
                }
            }
            if let quote = citation.quote, !quote.isEmpty {
                Text("“\(quote)”")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
                    .textSelection(.enabled)
                    .padding(.leading, 4)
            }
            if let note = citation.verifyNote, !note.isEmpty {
                Text(note)
                    .font(.caption2)
                    .foregroundStyle(citation.verified ? .green : .orange)
                    .padding(.leading, 4)
            }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            (citation.verified ? Color.green : Color.orange).opacity(0.05),
            in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
        )
    }

    // MARK: Section 4: Hypotheses

    private func hypothesesSection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "questionmark.diamond.fill", title: "待验证假设", count: card.hypotheses.count, tint: .purple) {
            if card.hypotheses.isEmpty {
                EmptySectionHint(text: card.isGenerating ? "假设识别中…" : "暂无待验证假设")
            } else {
                VStack(alignment: .leading, spacing: 9) {
                    ForEach(card.hypotheses) { item in
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: hypothesisSymbol(item.statusEnum))
                                    .font(.callout)
                                    .foregroundStyle(hypothesisColor(item.statusEnum))
                                    .padding(.top, 1)
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(item.hypothesis.isEmpty ? "（空假设）" : item.hypothesis)
                                        .font(.callout.weight(.medium))
                                        .strikethrough(item.statusEnum == .falsified, color: .secondary)
                                        .foregroundStyle(item.statusEnum == .falsified ? .secondary : .primary)
                                        .fixedSize(horizontal: false, vertical: true)
                                        .textSelection(.enabled)
                                    HStack(spacing: 8) {
                                        StatusPill(text: item.riskLabel, color: ConclusionCardFormatting.riskColor(item.riskIfFalse))
                                        if let method = item.verificationMethod, !method.isEmpty {
                                            Label(method, systemImage: "checklist")
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                                .lineLimit(2)
                                        }
                                        if let owner = item.ownerSuggestion, !owner.isEmpty {
                                            Label(owner, systemImage: "person")
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                                .lineLimit(1)
                                        }
                                    }
                                    CitationChipsRow(card: card, citationIDs: item.citationIDs) { cite in
                                        jump(cite)
                                    }
                                }
                                Spacer(minLength: 4)
                                Picker("状态", selection: Binding(
                                    get: { item.statusEnum },
                                    set: { newStatus in
                                        Task { await vm.updateHypothesisStatus(cardID: card.id, hypothesisID: item.id, status: newStatus) }
                                    }
                                )) {
                                    ForEach(HypothesisItemModel.Status.allCases, id: \.self) { status in
                                        Text(status.label).tag(status)
                                    }
                                }
                                .labelsHidden()
                                .pickerStyle(.menu)
                                .frame(width: 94)
                                .controlSize(.small)
                                .disabled(vm.isUpdatingConclusionCard)
                                .help("切换假设验证状态（失败自动回滚）")
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                }
            }
        }
    }

    private func hypothesisSymbol(_ status: HypothesisItemModel.Status) -> String {
        switch status {
        case .open: return "circle.dashed"
        case .verified: return "checkmark.circle.fill"
        case .falsified: return "xmark.circle.fill"
        }
    }

    private func hypothesisColor(_ status: HypothesisItemModel.Status) -> Color {
        switch status {
        case .open: return .purple
        case .verified: return .green
        case .falsified: return .red
        }
    }

    // MARK: Section 5: Action Items

    private func actionItemsSection(_ card: ConclusionCardModel) -> some View {
        CardSectionContainer(icon: "checklist", title: "行动项", count: card.actionItems.count, tint: .accentColor) {
            if card.actionItems.isEmpty {
                EmptySectionHint(text: card.isGenerating ? "行动项抽取中…" : "暂无明确行动项")
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(card.actionItems) { item in
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(alignment: .top, spacing: 8) {
                                Button {
                                    Task { await vm.toggleActionItemDone(cardID: card.id, item: item) }
                                } label: {
                                    Image(systemName: item.isDone ? "checkmark.square.fill" : "square")
                                        .font(.title3)
                                        .foregroundStyle(item.isDone ? .green : .secondary)
                                }
                                .buttonStyle(.plain)
                                .disabled(vm.isUpdatingConclusionCard)
                                .accessibilityLabel(item.isDone ? "标记「\(item.title)」为待办" : "标记「\(item.title)」为已完成")
                                .help(item.isDone ? "点击恢复为待办" : "点击标记为已完成")

                                VStack(alignment: .leading, spacing: 3) {
                                    HStack(spacing: 6) {
                                        Text(item.title.isEmpty ? "（空行动项）" : item.title)
                                            .font(.callout.weight(.medium))
                                            .strikethrough(item.isDone, color: .secondary)
                                            .foregroundStyle(item.isDone ? .secondary : .primary)
                                            .fixedSize(horizontal: false, vertical: true)
                                            .textSelection(.enabled)
                                        StatusPill(
                                            text: item.priority,
                                            color: ConclusionCardFormatting.priorityColor(item.priority)
                                        )
                                        StatusPill(
                                            text: item.statusLabel,
                                            color: item.isDone ? .green : (item.statusEnum == .inProgress ? .blue : .secondary)
                                        )
                                    }
                                    if let desc = item.description, !desc.isEmpty {
                                        Text(desc)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .fixedSize(horizontal: false, vertical: true)
                                            .textSelection(.enabled)
                                    }
                                    HStack(spacing: 10) {
                                        if let owner = item.owner, !owner.isEmpty {
                                            Label("负责人：\(owner)", systemImage: "person.crop.circle")
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                        }
                                        if let due = item.dueHint, !due.isEmpty {
                                            Label("期限：\(due)", systemImage: "calendar")
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                        }
                                    }
                                    CitationChipsRow(card: card, citationIDs: item.citationIDs) { cite in
                                        jump(cite)
                                    }
                                }
                                Spacer(minLength: 0)
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                    if card.pendingActionCount > 0 {
                        Text("剩余 \(card.pendingActionCount) 项未完成")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private func footerMeta(_ card: ConclusionCardModel) -> some View {
        HStack(spacing: 10) {
            if !card.createdBy.isEmpty {
                Text("创建者：\(card.createdBy)")
            }
            if !card.updatedAt.isEmpty {
                Text("更新于 \(ConclusionCardFormatting.formatDate(card.updatedAt))")
            }
            Spacer()
            Text("结论卡 ID：\(card.id)")
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .font(.caption2)
        .foregroundStyle(.secondary)
        .padding(.horizontal, 4)
    }

    // MARK: Actions

    private func jump(_ citation: CitationRefModel) {
        Task { await vm.jumpToCitation(citation) }
    }

    private func copyMarkdown() {
        guard let card = activeCard else { return }
        Task {
            guard let file = await vm.fetchConclusionCardExport(cardID: card.id, format: "markdown"),
                  let text = String(data: file.data, encoding: .utf8) else { return }
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
            ui.lastCopiedCardID = card.id
            vm.showToast(style: .success, message: "已复制 Markdown 结论卡")
            try? await Task.sleep(for: .seconds(1.6))
            if ui.lastCopiedCardID == card.id {
                ui.lastCopiedCardID = nil
            }
        }
    }

    private func exportCard(format: String) {
        guard let card = activeCard else { return }
        Task { @MainActor in
            guard let file = await vm.fetchConclusionCardExport(cardID: card.id, format: format) else { return }
            let panel = NSSavePanel()
            panel.title = "导出结论卡"
            panel.prompt = "导出"
            panel.nameFieldStringValue = file.filename
            panel.canCreateDirectories = true
            panel.isExtensionHidden = false
            switch format.lowercased() {
            case "markdown":
                panel.allowedContentTypes = [UTType(filenameExtension: "md") ?? .plainText]
            case "html":
                panel.allowedContentTypes = [.html]
            default:
                panel.allowedContentTypes = [.json]
            }
            guard panel.runModal() == .OK, let url = panel.url else { return }
            do {
                try file.data.write(to: url, options: .atomic)
                vm.showToast(style: .success, message: "已导出到 \(url.lastPathComponent)")
            } catch {
                vm.sheetErrorMessage = "写入导出文件失败: \(error.localizedDescription)"
                vm.showToast(style: .error, message: "写入导出文件失败")
            }
        }
    }

    private func promoteToMemories() {
        guard let card = activeCard else { return }
        let conclusionIDs = card.conclusions.map(\.id)
        let actionIDs = card.actionItems.map(\.id)
        let openHypothesisIDs = card.hypotheses.filter { $0.statusEnum == .open }.map(\.id)
        Task {
            await vm.promoteConclusionCardToMemories(
                cardID: card.id,
                conclusionIDs: conclusionIDs.isEmpty ? nil : conclusionIDs,
                actionItemIDs: actionIDs.isEmpty ? nil : actionIDs,
                hypothesisIDs: openHypothesisIDs.isEmpty ? nil : openHypothesisIDs,
                includeExecutiveSummary: !card.executiveSummary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            )
        }
    }

    private func enterReplay() {
        guard let card = activeCard else { return }
        let cardID = card.id
        vm.closeConclusionCardPanel()
        Task {
            try? await Task.sleep(for: .milliseconds(300))
            vm.openReplay(cardID: cardID)
        }
    }
}
