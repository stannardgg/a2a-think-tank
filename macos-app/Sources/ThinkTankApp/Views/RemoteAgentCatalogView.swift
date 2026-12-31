import SwiftUI

@MainActor
private final class RemoteAgentCatalogUIState: ObservableObject {
    @Published var quickConnectURL: String = ""
    @Published var quickConnectAuth: String = ""
    @Published var addToGroupOnInstall: Bool = true
}

private struct CatalogCategoryRow: Identifiable {
    let category: String
    let label: String
    let count: Int
    var id: String { category }
}

/// Remote Agent catalog marketplace: category filter, debounced search, quick URL connect and card grid.
struct RemoteAgentCatalogView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = RemoteAgentCatalogUIState()

    private let cardColumns = [GridItem(.adaptive(minimum: 310, maximum: 460), spacing: 12, alignment: .top)]

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            headerRow
            quickConnectBar
            searchAndFilterBar
            if let err = vm.catalogErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.catalogErrorMessage = nil
                }
            }
            HStack(alignment: .top, spacing: 14) {
                categorySidebar
                Divider()
                entriesPane
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .padding(20)
        .frame(minWidth: 940, idealWidth: 1060, maxWidth: 1280, minHeight: 620, idealHeight: 740, maxHeight: 900)
        .onAppear {
            if vm.catalogEntries.isEmpty && vm.catalogSources.isEmpty {
                Task { await vm.refreshCatalog() }
            }
        }
        .sheet(isPresented: $vm.showCatalogSourcesSheet) {
            CatalogSourcesSheetView(vm: vm)
        }
        .sheet(item: $vm.catalogInstallEntry) { entry in
            CatalogInstallSheetView(vm: vm, entry: entry)
        }
    }

    // MARK: - Header

    private var headerRow: some View {
        HStack(spacing: 12) {
            ZStack {
                RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                    .fill(Color.accentColor.opacity(0.14))
                    .frame(width: 38, height: 38)
                Image(systemName: "storefront.fill")
                    .font(.title3)
                    .foregroundStyle(.tint)
            }
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 2) {
                Text("Agent 市场")
                    .font(.title2.bold())
                Text("发现、探活并一键接入远程 A2A Agent；支持企业内网 Registry 与快速 URL 接入。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer(minLength: 8)

            AsyncActionButton(
                isLoading: vm.isLoadingCatalogEntries || vm.isLoadingCatalogSources,
                loadingTitle: "刷新中…",
                spinnerTint: .accentColor
            ) {
                Task { await vm.refreshCatalog() }
            } label: {
                Label("刷新", systemImage: "arrow.clockwise")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

            Button {
                vm.catalogErrorMessage = nil
                vm.showCatalogSourcesSheet = true
            } label: {
                Label("目录源 (\(vm.catalogSources.count))", systemImage: "cylinder.split.1x2")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .help("管理内置官方源与企业内网 Registry 订阅源")

            Button("关闭") {
                vm.closeAgentCatalog()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .keyboardShortcut(.cancelAction)
        }
    }

    // MARK: - Quick URL Connect Bar

    private var quickConnectBar: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "bolt.horizontal.circle.fill")
                    .foregroundStyle(.orange)
                    .accessibilityHidden(true)
                Text("快速 URL 接入")
                    .font(.caption.weight(.semibold))
                Text("粘贴任意远程 A2A 端点，自动探测 AgentCard 并注册为本地 Agent")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 6)
                if let group = vm.catalogTargetGroup {
                    Toggle("同时加入群聊「\(group.title)」", isOn: $ui.addToGroupOnInstall)
                        .toggleStyle(.checkbox)
                        .font(.caption)
                        .help("接入成功后自动把该 Agent 拉入当前群聊")
                }
            }

            HStack(spacing: 8) {
                TextField("远程 A2A 端点 URL（如 https://agent.example.com）", text: $ui.quickConnectURL)
                    .textFieldStyle(.roundedBorder)
                SecureField("Authorization Header（可选）", text: $ui.quickConnectAuth)
                    .textFieldStyle(.roundedBorder)
                    .frame(width: 220)
                AsyncActionButton(
                    isLoading: vm.isQuickConnectingCatalog,
                    loadingTitle: "接入中…",
                    spinnerTint: .white,
                    isDisabled: ui.quickConnectURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ) {
                    connectQuickURL()
                } label: {
                    Label("快速接入", systemImage: "bolt.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            }
        }
        .padding(12)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
        )
    }

    private func connectQuickURL() {
        let convID = ui.addToGroupOnInstall ? vm.catalogTargetGroup?.id : nil
        let url = ui.quickConnectURL
        let auth = ui.quickConnectAuth
        Task {
            if await vm.quickConnectCatalog(endpointURL: url, authHeader: auth, addToConversationID: convID) != nil {
                ui.quickConnectURL = ""
                ui.quickConnectAuth = ""
            }
        }
    }

    // MARK: - Search & Filters

    private var searchAndFilterBar: some View {
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("搜索名称、厂商、技能或标签…", text: $vm.catalogSearchQuery)
                    .textFieldStyle(.plain)
                if !vm.catalogSearchQuery.isEmpty {
                    Button {
                        vm.catalogSearchQuery = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清空搜索")
                }
                if vm.isLoadingCatalogEntries {
                    RotatingArcSpinner(size: 11, lineWidth: 1.5, tint: .accentColor)
                }
            }
            .padding(.horizontal, 9)
            .padding(.vertical, 6)
            .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
            )

            Picker("信任级别", selection: $vm.catalogTrustFilter) {
                ForEach(CatalogLabels.trustOptions) { opt in
                    Text(opt.label).tag(opt.value)
                }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .frame(width: 132)

            Picker("健康状态", selection: $vm.catalogHealthFilter) {
                ForEach(CatalogLabels.healthOptions) { opt in
                    Text(healthOptionLabel(opt)).tag(opt.value)
                }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .frame(width: 148)

            Picker("目录源", selection: $vm.catalogSourceFilter) {
                Text("全部目录源").tag(CatalogFilter.allValue)
                ForEach(vm.catalogSources) { source in
                    Text(source.name).tag(source.id)
                }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .frame(width: 150)

            if vm.hasActiveCatalogFilter {
                Button("重置筛选") {
                    vm.resetCatalogFilters()
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("清空搜索关键词与全部筛选条件")
            }
        }
    }

    private func healthOptionLabel(_ opt: CatalogSelectOption) -> String {
        guard opt.value != CatalogFilter.allValue else { return opt.label }
        let count = vm.catalogHealthCounts[opt.value] ?? 0
        return "\(opt.label) (\(count))"
    }

    // MARK: - Category Sidebar

    private var categorySidebar: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("分类")
                .font(.caption.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 4)
            ScrollView {
                VStack(alignment: .leading, spacing: 3) {
                    categoryRow(value: CatalogFilter.allValue, title: "全部", count: vm.catalogEntries.count, icon: "square.grid.2x2")
                    ForEach(categoryRows) { row in
                        categoryRow(value: row.category, title: row.label, count: row.count, icon: nil)
                    }
                }
            }
        }
        .frame(width: 176)
    }

    private var categoryRows: [CatalogCategoryRow] {
        var rows: [CatalogCategoryRow] = []
        let categories = vm.catalogCategories
        if vm.catalogCategory != CatalogFilter.allValue,
           !vm.catalogCategory.isEmpty,
           !categories.contains(where: { $0.category == vm.catalogCategory }) {
            rows.append(CatalogCategoryRow(
                category: vm.catalogCategory,
                label: CatalogLabels.categoryLabel(vm.catalogCategory),
                count: 0
            ))
        }
        for item in categories {
            rows.append(CatalogCategoryRow(
                category: item.category,
                label: CatalogLabels.categoryLabel(item.category),
                count: item.count
            ))
        }
        return rows
    }

    private func categoryRow(value: String, title: String, count: Int, icon: String?) -> some View {
        let selected = vm.catalogCategory == value
        return Button {
            vm.catalogCategory = value
        } label: {
            HStack(spacing: 6) {
                if let icon {
                    Image(systemName: icon)
                        .font(.caption)
                        .foregroundStyle(selected ? Color.accentColor : Color.secondary)
                        .accessibilityHidden(true)
                }
                Text(title)
                    .font(.callout.weight(selected ? .semibold : .regular))
                    .lineLimit(1)
                Spacer(minLength: 4)
                Text("\(count)")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                selected ? Color.accentColor.opacity(0.13) : Color.clear,
                in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
            )
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                    .strokeBorder(selected ? Color.accentColor.opacity(0.32) : Color.clear, lineWidth: 1)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("分类 \(title)，\(count) 个条目")
    }

    // MARK: - Entries Grid

    @ViewBuilder
    private var entriesPane: some View {
        let entries = vm.filteredCatalogEntries
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text("目录条目")
                    .font(.headline)
                Text("\(entries.count) / \(vm.catalogEntries.count)")
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .foregroundStyle(.secondary)
                if vm.catalogFilter.hasActiveQuery {
                    Text("关键词「\(vm.catalogFilter.normalizedQuery)」")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                Text("点击「探活」实时校验健康状态与延迟")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }

            if vm.isLoadingCatalogEntries && vm.catalogEntries.isEmpty {
                VStack(spacing: 10) {
                    RotatingArcSpinner(size: 22, lineWidth: 2, tint: .accentColor)
                    Text("正在加载 Agent 目录…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if entries.isEmpty {
                emptyCatalogState
            } else {
                ScrollView {
                    LazyVGrid(columns: cardColumns, alignment: .leading, spacing: 12) {
                        ForEach(entries) { entry in
                            CatalogEntryCardView(
                                entry: entry,
                                isProbing: vm.probingCatalogEntryIDs.contains(entry.id),
                                isInstalling: vm.installingCatalogEntryIDs.contains(entry.id),
                                isRefreshingAgent: vm.refreshingCatalogAgentIDs.contains(entry.id),
                                probeResult: vm.catalogProbeResults[entry.id],
                                onInstall: { handleInstallTap(entry) },
                                onProbe: { Task { _ = await vm.probeCatalogEntry(entry) } },
                                onOpenChat: { vm.openDirectChatFromCatalog(agentID: entry.installedAgentID ?? "") },
                                onRefreshCard: { Task { await vm.refreshCatalogInstalledAgent(entry) } }
                            )
                        }
                    }
                    .padding(.bottom, 8)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private var emptyCatalogState: some View {
        VStack(spacing: 12) {
            Image(systemName: vm.hasActiveCatalogFilter ? "line.3.horizontal.decrease.circle" : "shippingbox")
                .font(.system(size: 34))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(vm.hasActiveCatalogFilter ? "没有符合筛选条件的 Agent" : "目录中还没有可接入的 Agent")
                .font(.callout.weight(.semibold))
            Text(vm.hasActiveCatalogFilter
                ? "尝试调整关键词、分类、信任级别或健康状态筛选。"
                : "添加企业内网 Registry 清单，或在顶部直接粘贴远程 A2A 端点快速接入。")
                .font(.caption)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 380)
            HStack(spacing: 8) {
                if vm.hasActiveCatalogFilter {
                    Button("重置筛选") { vm.resetCatalogFilters() }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }
                Button {
                    vm.catalogErrorMessage = nil
                    vm.showCatalogSourcesSheet = true
                } label: {
                    Label("管理目录源", systemImage: "cylinder.split.1x2")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            }
        }
        .padding(28)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func handleInstallTap(_ entry: CatalogEntryModel) {
        if entry.requiresAuth && !entry.isInstalled {
            vm.openCatalogInstallSheet(for: entry)
            return
        }
        let convID = ui.addToGroupOnInstall ? vm.catalogTargetGroup?.id : nil
        Task {
            _ = await vm.installCatalogEntry(entry, addToConversationID: convID)
        }
    }
}

// MARK: - Entry Card

private struct CatalogEntryCardView: View {
    let entry: CatalogEntryModel
    let isProbing: Bool
    let isInstalling: Bool
    let isRefreshingAgent: Bool
    let probeResult: CatalogProbeResult?
    let onInstall: () -> Void
    let onProbe: () -> Void
    let onOpenChat: () -> Void
    let onRefreshCard: () -> Void

    private var healthTint: Color {
        switch entry.healthStatus.lowercased() {
        case "healthy": return .green
        case "degraded": return .orange
        case "unreachable": return .red
        default: return .secondary
        }
    }

    private var trustTint: Color {
        switch entry.trustLevel.lowercased() {
        case "verified": return .green
        case "community": return .blue
        default: return .secondary
        }
    }

    private var avatarSymbol: String {
        let raw = entry.avatar.trimmingCharacters(in: .whitespacesAndNewlines)
        return raw.isEmpty ? "globe.asia.australia.fill" : raw
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            cardHeader
            Text(entry.summary.isEmpty ? "暂无简介" : entry.summary)
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)

            statusRow

            if !modalityLabels.isEmpty || !entry.skills.isEmpty {
                skillsRow
            }

            if let probeResult {
                Text(probeResult.summaryText)
                    .font(.caption2)
                    .foregroundStyle(probeResult.healthy ? Color.green : Color.orange)
                    .lineLimit(2)
                    .help(probeResult.checkedAt.map { "最近探活：\(CatalogDateText.syncTime($0))" } ?? "")
            }

            Spacer(minLength: 0)

            Divider()

            actionRow
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.card))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.card)
                .strokeBorder(
                    entry.isInstalled ? Color.accentColor.opacity(0.38) : AppTheme.Border.hairline,
                    lineWidth: 1
                )
        )
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(entry.name)，\(entry.trustLabel)，\(entry.healthLabel)")
    }

    private var cardHeader: some View {
        HStack(alignment: .top, spacing: 10) {
            ZStack {
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .fill(Color.accentColor.opacity(0.12))
                    .frame(width: 36, height: 36)
                Image(systemName: avatarSymbol)
                    .font(.body.weight(.semibold))
                    .foregroundStyle(.tint)
            }
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 5) {
                    Text(entry.name)
                        .font(.callout.weight(.semibold))
                        .lineLimit(1)
                    if entry.isInstalled {
                        installedBadge
                    }
                }
                Text(entry.displayVendor)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }

            Spacer(minLength: 4)

            VStack(alignment: .trailing, spacing: 4) {
                badge(entry.trustLabel, tint: trustTint, icon: "checkmark.seal.fill")
                if entry.requiresAuth {
                    badge(entry.authLabel, tint: .orange, icon: "lock.fill")
                }
            }
        }
    }

    private var statusRow: some View {
        HStack(spacing: 8) {
            HStack(spacing: 4) {
                Circle()
                    .fill(healthTint)
                    .frame(width: 7, height: 7)
                    .accessibilityHidden(true)
                Text(entry.healthLabel)
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(healthTint)
            }
            Text(entry.latencyText)
                .font(.caption2.monospacedDigit())
                .foregroundStyle(.secondary)
            if !entry.protocolVersion.isEmpty {
                Text("A2A \(entry.protocolVersion)")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 4)
            if !entry.category.isEmpty {
                badge(entry.displayCategory, tint: .accentColor, icon: nil)
            }
        }
    }

    /// Modality / capability chips derived from static capabilities and the latest probe result.
    private var modalityLabels: [String] {
        var labels: [String] = []
        let caps = Set(entry.capabilities.map { $0.lowercased() })
        if caps.contains("streaming") { labels.append("流式") }
        if caps.contains("pushnotifications") { labels.append("推送") }
        if let probe = probeResult, !probe.inputModes.isEmpty {
            let modes = probe.inputModes.map { $0.lowercased() }
            if modes.contains(where: { $0.hasPrefix("image/") }) { labels.append("图片") }
            if modes.contains(where: { $0.hasPrefix("audio/") }) { labels.append("音频") }
            if modes.contains(where: { $0.hasPrefix("video/") }) { labels.append("视频") }
            if modes.contains(where: { $0.hasPrefix("text/") || $0.contains("json") || $0.contains("pdf") || $0.contains("document") || $0.contains("xml") }) {
                labels.append("文本")
            }
        }
        return labels
    }

    private var skillsRow: some View {
        HStack(spacing: 4) {
            ForEach(modalityLabels, id: \.self) { label in
                Text(label)
                    .font(.caption2.weight(.medium))
                    .lineLimit(1)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 2)
                    .background(Color.teal.opacity(0.12), in: Capsule())
                    .foregroundStyle(.teal)
            }
            ForEach(Array(entry.skills.prefix(3))) { skill in
                Text(skill.displayName)
                    .font(.caption2)
                    .lineLimit(1)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 2)
                    .background(AppTheme.subtleFill, in: Capsule())
                    .help(skill.description ?? skill.displayName)
            }
            if entry.skills.count > 3 {
                Text("+\(entry.skills.count - 3)")
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(.secondary)
                    .help(entry.skills.dropFirst(3).map(\.displayName).joined(separator: "、"))
            }
        }
    }

    private var actionRow: some View {
        HStack(spacing: 6) {
            if entry.isInstalled {
                Button(action: onOpenChat) {
                    Label("已接入 · 去对话", systemImage: "bubble.left.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                .help("直接打开该 Agent 的单聊视图")

                Spacer(minLength: 4)

                AsyncActionButton(
                    isLoading: isRefreshingAgent,
                    loadingTitle: "更新中…",
                    spinnerTint: .accentColor
                ) {
                    onRefreshCard()
                } label: {
                    Label("更新卡片", systemImage: "arrow.triangle.2.circlepath")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("重新拉取远程 AgentCard 并刷新该 Agent 的技能与能力声明")
            } else {
                AsyncActionButton(
                    isLoading: isInstalling,
                    loadingTitle: "接入中…",
                    spinnerTint: .white
                ) {
                    onInstall()
                } label: {
                    Label(entry.requiresAuth ? "凭证接入" : "一键接入", systemImage: "arrow.down.circle.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                .help(entry.requiresAuth ? "该条目需要 \(entry.authLabel)，将弹出凭证输入框" : "账号无需凭证，点击直接接入为本地 Agent")

                Spacer(minLength: 4)

                AsyncActionButton(
                    isLoading: isProbing,
                    loadingTitle: "探活中…",
                    spinnerTint: .accentColor
                ) {
                    onProbe()
                } label: {
                    Label("探活", systemImage: "waveform.path.ecg")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("实时探测远程 AgentCard，校验协议版本与健康状态")
            }
        }
    }

    private var installedBadge: some View {
        HStack(spacing: 2) {
            Image(systemName: "checkmark.circle.fill")
                .font(.system(size: 8.5, weight: .bold))
            Text("已接入")
                .font(.caption2.weight(.bold))
        }
        .padding(.horizontal, 5)
        .padding(.vertical, 1)
        .background(Color.green.opacity(0.15), in: Capsule())
        .foregroundStyle(.green)
    }

    private func badge(_ text: String, tint: Color, icon: String?) -> some View {
        HStack(spacing: 3) {
            if let icon {
                Image(systemName: icon)
                    .font(.system(size: 8.5, weight: .semibold))
            }
            Text(text)
                .font(.caption2.weight(.semibold))
                .lineLimit(1)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(tint.opacity(0.13), in: Capsule())
        .overlay(Capsule().strokeBorder(tint.opacity(0.25), lineWidth: 0.8))
        .foregroundStyle(tint)
    }
}
