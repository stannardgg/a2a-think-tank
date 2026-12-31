import Charts
import SwiftUI

@MainActor
private final class TokenUsageDashboardUIState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var conversationFilterType: String = "" // "" | "direct" | "group"
    @Published var searchQuery: String = ""
    @Published var onlyCurrentConversationRecords: Bool = false
}

struct TokenUsageDashboardView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = TokenUsageDashboardUIState()

    private var todayStats: EffectiveTokenUsage {
        vm.effectiveTodayTokenUsage
    }

    private var allTimeStats: EffectiveTokenUsage {
        vm.effectiveAllTimeTokenUsage
    }

    private var currentConvStats: EffectiveTokenUsage {
        vm.currentConversationTokenUsage
    }

    private var filteredConversations: [(item: ConversationTokenStatsModel, effective: EffectiveTokenUsage)] {
        let query = ui.searchQuery.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let merged: [(item: ConversationTokenStatsModel, effective: EffectiveTokenUsage)] = vm.tokenUsageOverview.conversations.compactMap { item in
            if !ui.conversationFilterType.isEmpty && item.conversationType != ui.conversationFilterType {
                return nil
            }
            if !query.isEmpty && !item.conversationTitle.lowercased().contains(query) {
                return nil
            }
            let eff = vm.effectiveConversationUsage(for: item.conversationID)
            return (item: item, effective: eff)
        }
        return merged.sorted { a, b in
            if a.effective.totalTokens != b.effective.totalTokens {
                return a.effective.totalTokens > b.effective.totalTokens
            }
            if a.effective.isLive != b.effective.isLive {
                return a.effective.isLive
            }
            return (a.item.lastUsedAt ?? "") > (b.item.lastUsedAt ?? "")
        }
    }

    private var effectiveDailyList: [DailyTokenStatsModel] {
        let todayKey = ThinkTankViewModel.localTodayKey()
        let liveToday = todayStats
        var list = vm.tokenUsageOverview.daily
        if let idx = list.firstIndex(where: { $0.date == todayKey }) {
            list[idx] = DailyTokenStatsModel(
                date: todayKey,
                inputTokens: liveToday.inputTokens,
                outputTokens: liveToday.outputTokens,
                totalTokens: liveToday.totalTokens,
                callCount: liveToday.callCount,
                estimatedCalls: liveToday.estimatedCalls
            )
        } else if liveToday.totalTokens > 0 || liveToday.isLive {
            list.insert(
                DailyTokenStatsModel(
                    date: todayKey,
                    inputTokens: liveToday.inputTokens,
                    outputTokens: liveToday.outputTokens,
                    totalTokens: liveToday.totalTokens,
                    callCount: liveToday.callCount,
                    estimatedCalls: liveToday.estimatedCalls
                ),
                at: 0
            )
        }
        return list.sorted { $0.date > $1.date }
    }

    private var filteredRecords: [TokenUsageRecordModel] {
        if ui.onlyCurrentConversationRecords, let convID = vm.currentConversation?.id {
            return vm.recentTokenRecords.filter { $0.conversationID == convID }
        }
        return vm.recentTokenRecords
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            // Header
            HStack(spacing: 10) {
                Label("Token 用量实时统计", systemImage: "chart.bar.xaxis")
                    .font(.title2.bold())

                if todayStats.isLive {
                    StatusPill(text: "实时统计中", color: .green, icon: "dot.radiowaves.left.and.right")
                }

                Spacer()

                AsyncActionButton(
                    isLoading: vm.isLoadingTokenUsage,
                    loadingTitle: "刷新中…",
                    spinnerTint: .accentColor
                ) {
                    Task {
                        await vm.refreshTokenUsageOverview(days: vm.tokenUsageDays)
                        await vm.refreshRecentTokenRecords(
                            conversationID: ui.onlyCurrentConversationRecords ? vm.currentConversation?.id : nil
                        )
                    }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                Button("关闭") {
                    vm.showTokenUsageSheet = false
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            // KPI Summary Strip
            HStack(spacing: 10) {
                kpiCard(
                    title: "今日总消耗",
                    subtitle: ThinkTankViewModel.localTodayKey(),
                    usage: todayStats,
                    accent: .accentColor,
                    icon: "sun.max.fill"
                )

                if let conv = vm.currentConversation {
                    kpiCard(
                        title: "当前对话消耗",
                        subtitle: conv.title,
                        usage: currentConvStats,
                        accent: .teal,
                        icon: conv.isGroup ? "person.3.fill" : "bubble.left.and.bubble.right.fill"
                    )
                }

                kpiCard(
                    title: "历史累计总消耗",
                    subtitle: "共 \(vm.tokenUsageOverview.conversations.filter { $0.totalTokens > 0 }.count) 个有消耗会话",
                    usage: allTimeStats,
                    accent: .indigo,
                    icon: "sum"
                )
            }

            // Segmented Tabs
            Picker("", selection: $ui.selectedTab) {
                Text("各对话用量").tag(0)
                Text("每日总消耗").tag(1)
                Text("调用明细").tag(2)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            // Tab Body
            switch ui.selectedTab {
            case 0:
                conversationsTab
            case 1:
                dailyTab
            default:
                recordsTab
            }
        }
        .padding(20)
        .frame(minWidth: 720, idealWidth: 820, maxWidth: 960, minHeight: 520, idealHeight: 620, maxHeight: 760)
    }

    // MARK: - KPI Card

    private func kpiCard(
        title: String,
        subtitle: String,
        usage: EffectiveTokenUsage,
        accent: Color,
        icon: String
    ) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: icon)
                    .font(.caption)
                    .foregroundStyle(accent)
                Text(title)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                Spacer()
                if usage.isLive {
                    PulsingDotIndicator(color: .green, size: 6)
                }
            }

            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(TokenNumberFormatter.exact(usage.totalTokens))
                    .font(.title2.bold().monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)
                Text("tokens")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }

            HStack(spacing: 10) {
                Label("入 \(TokenNumberFormatter.exact(usage.inputTokens))", systemImage: "arrow.up.circle.fill")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.blue)
                    .lineLimit(1)
                Label("出 \(TokenNumberFormatter.exact(usage.outputTokens))", systemImage: "arrow.down.circle.fill")
                    .font(.caption2.monospacedDigit())
                    .contentTransition(.numericText())
                    .foregroundStyle(.purple)
                    .lineLimit(1)
            }

            HStack {
                Text(subtitle)
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Spacer()
                Text("\(usage.callCount) 次调用")
                    .font(.caption2.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(usage.isLive ? Color.green.opacity(0.42) : AppTheme.subtleBorder, lineWidth: 1)
        )
    }

    // MARK: - Tab 0: Per-Conversation Breakdown

    private var conversationsTab: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                Picker("会话类型", selection: $ui.conversationFilterType) {
                    Text("全部").tag("")
                    Text("单聊").tag("direct")
                    Text("群聊").tag("group")
                }
                .labelsHidden()
                .pickerStyle(.segmented)
                .frame(width: 190)

                TextField("按对话名称筛选…", text: $ui.searchQuery)
                    .textFieldStyle(.roundedBorder)

                Text("共 \(filteredConversations.count) 个对话")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            // Table Header
            HStack(spacing: 10) {
                Text("对话")
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text("输入")
                    .frame(width: 96, alignment: .trailing)
                Text("输出")
                    .frame(width: 96, alignment: .trailing)
                Text("总和")
                    .frame(width: 108, alignment: .trailing)
                Text("调用")
                    .frame(width: 56, alignment: .trailing)
            }
            .font(.caption.weight(.semibold))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))

            if filteredConversations.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "bubble.left.and.text.bubble.right")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("暂无匹配的对话 Token 记录")
                        .font(.headline)
                        .foregroundStyle(.secondary)
                    Text("发送消息后，系统会自动实时统计每个对话的输入、输出与总和 Token 用量。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 6) {
                        ForEach(filteredConversations, id: \.item.id) { entry in
                            conversationUsageRow(entry.item, effective: entry.effective)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    private func conversationUsageRow(
        _ item: ConversationTokenStatsModel,
        effective: EffectiveTokenUsage
    ) -> some View {
        let isCurrent = vm.currentConversation?.id == item.conversationID
        let inputRatio: Double = effective.totalTokens > 0
            ? min(1, max(0, Double(effective.inputTokens) / Double(effective.totalTokens)))
            : 0.5

        return Button {
            vm.jumpToConversation(conversationID: item.conversationID, type: item.conversationType)
        } label: {
            VStack(spacing: 6) {
                HStack(spacing: 10) {
                    HStack(spacing: 8) {
                        Image(systemName: item.conversationType == "group" ? "person.3.fill" : "bubble.left.fill")
                            .font(.caption)
                            .foregroundStyle(isCurrent ? Color.accentColor : Color.secondary)
                            .frame(width: 16)

                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(item.conversationTitle)
                                    .font(.callout.weight(.medium))
                                    .foregroundStyle(.primary)
                                    .lineLimit(1)

                                if isCurrent {
                                    StatusPill(text: "当前", color: .accentColor)
                                }
                                if effective.isLive {
                                    StatusPill(text: "实时", color: .green)
                                }
                                if effective.estimatedCalls > 0 && effective.estimatedCalls == effective.callCount {
                                    Text("估算")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Text(item.conversationType == "group" ? "多 Agent 群聊" : "单聊会话")
                                .font(.caption2)
                                .foregroundStyle(.tertiary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    Text(TokenNumberFormatter.exact(effective.inputTokens))
                        .font(.callout.monospacedDigit())
                        .foregroundStyle(.blue)
                        .frame(width: 96, alignment: .trailing)

                    Text(TokenNumberFormatter.exact(effective.outputTokens))
                        .font(.callout.monospacedDigit())
                        .foregroundStyle(.purple)
                        .frame(width: 96, alignment: .trailing)

                    Text(TokenNumberFormatter.exact(effective.totalTokens))
                        .font(.callout.bold().monospacedDigit())
                        .foregroundStyle(.primary)
                        .frame(width: 108, alignment: .trailing)

                    Text("\(effective.callCount)")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .frame(width: 56, alignment: .trailing)
                }

                // Subtle input vs output visual split bar
                if effective.totalTokens > 0 {
                    GeometryReader { geo in
                        HStack(spacing: 1) {
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Color.blue.opacity(0.65))
                                .frame(width: max(2, geo.size.width * inputRatio))
                            RoundedRectangle(cornerRadius: 2)
                                .fill(Color.purple.opacity(0.65))
                                .frame(maxWidth: .infinity)
                        }
                    }
                    .frame(height: 3)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: effective.isLive ? .green : .accentColor,
                cornerRadius: AppTheme.Radius.md,
                isSelected: isCurrent,
                baseFill: isCurrent ? Color.accentColor.opacity(0.07) : AppTheme.cardSurface,
                borderColor: effective.isLive ? Color.green.opacity(0.45) : AppTheme.subtleBorder
            )
        )
        .help("点击切换到「\(item.conversationTitle)」")
    }

    // MARK: - Tab 1: Daily Total Consumption

    private struct DailyChartSlice: Identifiable {
        let id: String
        let date: String
        let shortDate: String
        let series: String
        let tokens: Int64
    }

    private var dailyChartSlices: [DailyChartSlice] {
        let chronological = effectiveDailyList.reversed()
        var out: [DailyChartSlice] = []
        for day in chronological {
            let shortLabel = day.date.count >= 10 ? String(day.date.dropFirst(5)) : day.date
            out.append(DailyChartSlice(
                id: "\(day.date)-in",
                date: day.date,
                shortDate: shortLabel,
                series: "输入 Token",
                tokens: day.inputTokens
            ))
            out.append(DailyChartSlice(
                id: "\(day.date)-out",
                date: day.date,
                shortDate: shortLabel,
                series: "输出 Token",
                tokens: day.outputTokens
            ))
        }
        return out
    }

    private var dailyTab: some View {
        let dailyRows = effectiveDailyList
        let todayKey = ThinkTankViewModel.localTodayKey()
        let periodTotal = dailyRows.reduce(Int64(0)) { $0 + $1.totalTokens }

        return VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Picker("统计周期", selection: Binding(
                    get: { vm.tokenUsageDays },
                    set: { newDays in
                        Task { await vm.refreshTokenUsageOverview(days: newDays) }
                    }
                )) {
                    Text("近 7 天").tag(7)
                    Text("近 14 天").tag(14)
                    Text("近 30 天").tag(30)
                }
                .labelsHidden()
                .pickerStyle(.segmented)
                .frame(width: 240)

                Spacer()

                Text("近 \(vm.tokenUsageDays) 天合计：\(TokenNumberFormatter.exact(periodTotal)) tokens")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }

            if dailyRows.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "calendar.badge.clock")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("该周期内暂无 Token 消耗记录")
                        .font(.headline)
                        .foregroundStyle(.secondary)
                    Text("每次对话、工具调用、上下文压缩与记忆提炼都会自动按自然日累计。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                // Stacked Daily Chart (Input + Output)
                VStack(alignment: .leading, spacing: 6) {
                    Chart(dailyChartSlices) { slice in
                        BarMark(
                            x: .value("日期", slice.shortDate),
                            y: .value("Tokens", slice.tokens)
                        )
                        .foregroundStyle(by: .value("类型", slice.series))
                        .cornerRadius(3)
                    }
                    .chartForegroundStyleScale([
                        "输入 Token": Color.blue.opacity(0.80),
                        "输出 Token": Color.purple.opacity(0.80)
                    ])
                    .chartLegend(position: .top, alignment: .trailing)
                    .frame(height: 165)
                }
                .padding(12)
                .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                        .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
                )

                // Daily Table Header
                HStack(spacing: 10) {
                    Text("日期")
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Text("输入")
                        .frame(width: 110, alignment: .trailing)
                    Text("输出")
                        .frame(width: 110, alignment: .trailing)
                    Text("每日总消耗")
                        .frame(width: 120, alignment: .trailing)
                    Text("调用次数")
                        .frame(width: 72, alignment: .trailing)
                }
                .font(.caption.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))

                ScrollView {
                    LazyVStack(spacing: 5) {
                        ForEach(dailyRows) { day in
                            let isToday = day.date == todayKey
                            HStack(spacing: 10) {
                                HStack(spacing: 6) {
                                    Text(day.date)
                                        .font(.callout.monospacedDigit().weight(isToday ? .semibold : .regular))
                                    if isToday {
                                        StatusPill(text: "今日", color: .accentColor)
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)

                                Text(TokenNumberFormatter.exact(day.inputTokens))
                                    .font(.callout.monospacedDigit())
                                    .foregroundStyle(.blue)
                                    .frame(width: 110, alignment: .trailing)

                                Text(TokenNumberFormatter.exact(day.outputTokens))
                                    .font(.callout.monospacedDigit())
                                    .foregroundStyle(.purple)
                                    .frame(width: 110, alignment: .trailing)

                                Text(TokenNumberFormatter.exact(day.totalTokens))
                                    .font(.callout.bold().monospacedDigit())
                                    .foregroundStyle(.primary)
                                    .frame(width: 120, alignment: .trailing)

                                Text("\(day.callCount)")
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(.secondary)
                                    .frame(width: 72, alignment: .trailing)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .background(
                                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                                    .fill(isToday ? Color.accentColor.opacity(0.07) : AppTheme.cardSurface)
                            )
                            .overlay(
                                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                                    .strokeBorder(isToday ? Color.accentColor.opacity(0.32) : AppTheme.subtleBorder, lineWidth: 1)
                            )
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    // MARK: - Tab 2: Live Call Records

    private var recordsTab: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                if let conv = vm.currentConversation {
                    Toggle("仅显示当前对话「\(conv.title)」", isOn: $ui.onlyCurrentConversationRecords)
                        .toggleStyle(.checkbox)
                        .onChange(of: ui.onlyCurrentConversationRecords) { _, onlyCurrent in
                            Task {
                                await vm.refreshRecentTokenRecords(conversationID: onlyCurrent ? conv.id : nil)
                            }
                        }
                } else {
                    Text("最近 LLM 调用明细（实时推送）")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Text("显示最近 \(filteredRecords.count) 条")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            if filteredRecords.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "list.bullet.rectangle")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("暂无调用明细")
                        .font(.headline)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 6) {
                        ForEach(filteredRecords) { rec in
                            HStack(spacing: 10) {
                                VStack(alignment: .leading, spacing: 3) {
                                    HStack(spacing: 6) {
                                        Text(vm.conversationTitle(for: rec.conversationID))
                                            .font(.callout.weight(.medium))
                                            .lineLimit(1)
                                        StatusPill(text: TokenNumberFormatter.sourceLabel(rec.source), color: sourceColor(rec.source))
                                        if rec.estimated {
                                            StatusPill(text: "估算", color: .orange)
                                        }
                                    }
                                    HStack(spacing: 8) {
                                        Text(formatRecordTime(rec.createdAt))
                                            .font(.caption2.monospacedDigit())
                                            .foregroundStyle(.secondary)
                                        if let model = rec.model, !model.isEmpty {
                                            Text([rec.provider, model].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                                                .font(.caption2)
                                                .foregroundStyle(.tertiary)
                                                .lineLimit(1)
                                        }
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)

                                HStack(spacing: 10) {
                                    Text("入 \(TokenNumberFormatter.exact(rec.inputTokens))")
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.blue)
                                    Text("出 \(TokenNumberFormatter.exact(rec.outputTokens))")
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.purple)
                                    Text("总 \(TokenNumberFormatter.exact(rec.totalTokens))")
                                        .font(.caption.bold().monospacedDigit())
                                        .foregroundStyle(.primary)
                                        .frame(minWidth: 68, alignment: .trailing)
                                }
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                            .overlay(
                                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
                            )
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    private func sourceColor(_ source: String) -> Color {
        switch source {
        case "chat": return .accentColor
        case "harness": return .teal
        case "summary": return .indigo
        case "memory_extract": return .purple
        case "moderator_route": return .orange
        default: return .secondary
        }
    }

    private func formatRecordTime(_ raw: String) -> String {
        let isoFrac = ISO8601DateFormatter()
        isoFrac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let iso = ISO8601DateFormatter()
        let date = isoFrac.date(from: raw) ?? iso.date(from: raw)
        guard let date else {
            return raw.count >= 19 ? String(raw.prefix(19)).replacingOccurrences(of: "T", with: " ") : raw
        }
        let f = DateFormatter()
        f.locale = Locale(identifier: "zh_CN")
        f.timeZone = .current
        f.dateFormat = "MM-dd HH:mm:ss"
        return f.string(from: date)
    }
}
