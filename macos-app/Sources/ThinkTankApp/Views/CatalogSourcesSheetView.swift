import SwiftUI

@MainActor
private final class CatalogSourcesUIState: ObservableObject {
    @Published var name: String = ""
    @Published var url: String = ""
    @Published var authHeader: String = ""
    @Published var trustLevel: String = "community"
    @Published var syncIntervalMinutes: Int = 60
    @Published var isCreating: Bool = false
    @Published var pendingDelete: CatalogSourceModel?
}

/// Manages built-in and enterprise (remote_url / local_file) catalog subscription sources.
struct CatalogSourcesSheetView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = CatalogSourcesUIState()

    private let intervalOptions: [CatalogSelectOption] = [
        CatalogSelectOption(value: "15", label: "每 15 分钟"),
        CatalogSelectOption(value: "30", label: "每 30 分钟"),
        CatalogSelectOption(value: "60", label: "每小时"),
        CatalogSelectOption(value: "180", label: "每 3 小时"),
        CatalogSelectOption(value: "720", label: "每 12 小时")
    ]

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            headerRow

            if let err = vm.catalogErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.catalogErrorMessage = nil
                }
            }

            if let notice = vm.catalogLastSyncMessage, !notice.isEmpty {
                noticeBanner(notice)
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    sourcesSection
                    addSourceSection
                }
                .padding(.bottom, 6)
            }
        }
        .padding(20)
        .frame(minWidth: 660, idealWidth: 780, maxWidth: 920, minHeight: 540, idealHeight: 660, maxHeight: 820)
        .onAppear {
            if vm.catalogSources.isEmpty {
                Task { await vm.refreshCatalogSources() }
            }
        }
        .confirmationDialog(
            ui.pendingDelete.map { "确认删除目录源「\($0.name)」？" } ?? "",
            isPresented: Binding(
                get: { ui.pendingDelete != nil },
                set: { if !$0 { ui.pendingDelete = nil } }
            ),
            titleVisibility: .visible,
            presenting: ui.pendingDelete
        ) { source in
            Button("确认删除", role: .destructive) {
                ui.pendingDelete = nil
                Task { await vm.deleteCatalogSource(source) }
            }
            Button("取消", role: .cancel) {
                ui.pendingDelete = nil
            }
        } message: { source in
            Text("删除后「\(source.name)」将从订阅列表移除，已同步的 \(source.entryCount) 个目录条目会一并清理；已接入本地的 Agent 不受影响。")
        }
    }

    // MARK: - Header

    private var headerRow: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text("目录源管理")
                    .font(.title2.bold())
                Text("管理内置官方源与企业内网 Registry 订阅源，支持 Manifest v1 清单的定时同步与手动同步。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer(minLength: 8)

            AsyncActionButton(
                isLoading: vm.isLoadingCatalogSources,
                loadingTitle: "刷新中…",
                spinnerTint: .accentColor
            ) {
                Task { await vm.refreshCatalogSources() }
            } label: {
                Label("刷新", systemImage: "arrow.clockwise")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

            Button("关闭") {
                vm.showCatalogSourcesSheet = false
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .keyboardShortcut(.cancelAction)
        }
    }

    private func noticeBanner(_ text: String) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "checkmark.circle.fill")
                .font(.caption)
                .foregroundStyle(.green)
            Text(text)
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(2)
            Spacer(minLength: 4)
            Button {
                vm.catalogLastSyncMessage = nil
            } label: {
                Image(systemName: "xmark")
                    .font(.caption2.weight(.semibold))
            }
            .buttonStyle(.plain)
            .foregroundStyle(.secondary)
            .accessibilityLabel("关闭同步提示")
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .background(Color.green.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(Color.green.opacity(0.25), lineWidth: 1)
        )
    }

    // MARK: - Sources List

    private var sourcesSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text("已订阅目录源")
                    .font(.headline)
                Text("\(vm.catalogSources.count)")
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(Color.accentColor.opacity(0.12), in: Capsule())
                    .foregroundStyle(Color.accentColor)
                Spacer()
                Text("内置源随应用自动创建；远程源支持自定义 Authorization Header")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }

            if vm.catalogSources.isEmpty {
                if vm.isLoadingCatalogSources {
                    HStack(spacing: 8) {
                        RotatingArcSpinner(size: 14, lineWidth: 1.8, tint: .accentColor)
                        Text("正在加载目录源…")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 16)
                } else {
                    Text("尚未配置任何目录源。可在下方添加企业内网 Registry 清单。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .padding(.vertical, 12)
                }
            } else {
                ForEach(vm.catalogSources) { source in
                    sourceCard(source)
                }
            }
        }
    }

    private func sourceCard(_ source: CatalogSourceModel) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 9) {
                Image(systemName: source.isBuiltin ? "shippingbox.fill" : "building.2.fill")
                    .font(.body)
                    .foregroundStyle(source.isBuiltin ? Color.accentColor : Color.teal)
                    .frame(width: 22)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 5) {
                        Text(source.name)
                            .font(.callout.weight(.semibold))
                            .lineLimit(1)
                        badge(source.sourceTypeLabel, tint: source.isBuiltin ? .accentColor : .teal, icon: nil)
                        badge(source.trustLabel, tint: trustTint(source.trustLevel), icon: nil)
                        if source.hasAuthHeader {
                            badge("已配置鉴权", tint: .orange, icon: "lock.fill")
                        }
                        if !source.enabled {
                            badge("已停用", tint: .secondary, icon: nil)
                        }
                    }
                    Text(source.isBuiltin ? "官方权威精选，随应用自动创建并定时同步" : (source.url.isEmpty ? "（未填写清单 URL）" : source.url))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                }

                Spacer(minLength: 6)

                AsyncActionButton(
                    isLoading: vm.isSyncingCatalogSourceID == source.id,
                    loadingTitle: "同步中…",
                    spinnerTint: .accentColor,
                    isDisabled: vm.isSyncingCatalogSourceID != nil && vm.isSyncingCatalogSourceID != source.id
                ) {
                    Task { _ = await vm.syncCatalogSource(source) }
                } label: {
                    Label("立即同步", systemImage: "arrow.clockwise")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("立即从该目录源拉取 Manifest v1 清单")

                if !source.isBuiltin {
                    Button {
                        ui.pendingDelete = source
                    } label: {
                        Label("删除", systemImage: "trash")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .small))
                    .help("删除该目录源及其已同步条目")
                }
            }

            HStack(spacing: 14) {
                metaItem(icon: "shippingbox", text: "\(source.entryCount) 个条目")
                metaItem(icon: "clock", text: "最近同步：\(CatalogDateText.syncTime(source.lastSyncedAt))")
                metaItem(icon: "repeat", text: "同步间隔：\(intervalLabel(source.syncIntervalMinutes))")
                Spacer(minLength: 0)
            }
            .padding(.leading, 31)

            if let err = source.lastError, !err.isEmpty {
                HStack(alignment: .top, spacing: 5) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.caption2)
                        .foregroundStyle(.red)
                    Text("上次同步失败：\(err)")
                        .font(.caption)
                        .foregroundStyle(.red)
                        .lineLimit(3)
                        .textSelection(.enabled)
                    Spacer(minLength: 0)
                }
                .padding(.leading, 31)
            } else if source.lastSyncedAt != nil {
                HStack(spacing: 5) {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.caption2)
                        .foregroundStyle(.green)
                    Text("同步正常")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                }
                .padding(.leading, 31)
            }
        }
        .padding(12)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(source.hasSyncError ? Color.red.opacity(0.35) : AppTheme.Border.hairline, lineWidth: 1)
        )
    }

    private func metaItem(icon: String, text: String) -> some View {
        HStack(spacing: 4) {
            Image(systemName: icon)
                .font(.caption2)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(text)
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(1)
        }
    }

    // MARK: - Add Source Form

    private var addSourceSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "plus.square.on.square")
                    .foregroundStyle(.tint)
                Text("添加企业内网 Registry")
                    .font(.headline)
                Spacer()
                Text("Manifest v1（schema_version = 1.0）")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }

            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text("目录源名称")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        TextField("如：Acme 内部 Agent Registry", text: $ui.name)
                            .textFieldStyle(.roundedBorder)
                    }
                    VStack(alignment: .leading, spacing: 3) {
                        Text("信任级别")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        Picker("信任级别", selection: $ui.trustLevel) {
                            Text("社区").tag("community")
                            Text("已认证").tag("verified")
                            Text("未验证").tag("unverified")
                        }
                        .labelsHidden()
                        .pickerStyle(.menu)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(width: 150)
                }

                VStack(alignment: .leading, spacing: 3) {
                    Text("Manifest v1 清单 URL")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                    TextField("https://registry.acme.internal/catalog.json", text: $ui.url)
                        .textFieldStyle(.roundedBorder)
                }

                HStack(alignment: .bottom, spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text("Authorization Header（可选，用于私有 Registry 鉴权）")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        SecureField("如：Bearer eyJhbGciOi… 或 Basic …", text: $ui.authHeader)
                            .textFieldStyle(.roundedBorder)
                    }
                    VStack(alignment: .leading, spacing: 3) {
                        Text("定时同步")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        Picker("同步间隔", selection: $ui.syncIntervalMinutes) {
                            ForEach(intervalOptions) { opt in
                                Text(opt.label).tag(Int(opt.value) ?? 60)
                            }
                        }
                        .labelsHidden()
                        .pickerStyle(.menu)
                        .frame(width: 130)
                    }
                }

                HStack(spacing: 8) {
                    Text("清单地址需返回 Catalog Manifest v1；server 部署模式仅允许公网地址，local 模式允许本机环回地址。")
                        .font(.caption2)
                        .foregroundStyle(.tertiary)
                        .lineLimit(2)
                    Spacer(minLength: 8)
                    AsyncActionButton(
                        isLoading: ui.isCreating,
                        loadingTitle: "添加并同步中…",
                        spinnerTint: .white,
                        isDisabled: ui.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            || ui.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ) {
                        submitNewSource()
                    } label: {
                        Label("添加并同步", systemImage: "plus.circle.fill")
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
    }

    private func submitNewSource() {
        guard !ui.isCreating else { return }
        ui.isCreating = true
        let name = ui.name
        let url = ui.url
        let auth = ui.authHeader
        let trust = ui.trustLevel
        let interval = ui.syncIntervalMinutes
        Task {
            let ok = await vm.createCatalogSource(
                name: name,
                url: url,
                authHeader: auth,
                trustLevel: trust,
                syncIntervalMinutes: interval
            )
            ui.isCreating = false
            if ok {
                ui.name = ""
                ui.url = ""
                ui.authHeader = ""
                ui.trustLevel = "community"
                ui.syncIntervalMinutes = 60
            }
        }
    }

    private func trustTint(_ raw: String) -> Color {
        switch raw.lowercased() {
        case "verified": return .green
        case "community": return .blue
        default: return .secondary
        }
    }

    private func intervalLabel(_ minutes: Int) -> String {
        if minutes <= 0 { return "手动" }
        if minutes < 60 { return "每 \(minutes) 分钟" }
        if minutes % 60 == 0 {
            let hours = minutes / 60
            return hours == 1 ? "每小时" : "每 \(hours) 小时"
        }
        return "每 \(minutes) 分钟"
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
