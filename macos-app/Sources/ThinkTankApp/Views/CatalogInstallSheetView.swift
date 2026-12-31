import SwiftUI

@MainActor
private final class CatalogInstallUIState: ObservableObject {
    @Published var authHeader: String = ""
    @Published var customName: String = ""
    @Published var duplicatePolicy: String = "reuse"
    @Published var addToGroup: Bool = true
    @Published var isTesting: Bool = false
    @Published var testResult: CatalogProbeResult? = nil
}

/// Lightweight credential sheet shown before installing catalog entries that require auth.
struct CatalogInstallSheetView: View {
    @ObservedObject var vm: ThinkTankViewModel
    let entry: CatalogEntryModel
    @StateObject private var ui = CatalogInstallUIState()

    private var trimmedAuth: String {
        ui.authHeader.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var needsCredential: Bool {
        entry.requiresAuth && trimmedAuth.isEmpty && !entry.isInstalled
    }

    private var isInstalling: Bool {
        vm.installingCatalogEntryIDs.contains(entry.id)
    }

    private var credentialPlaceholder: String {
        switch entry.normalizedAuthScheme {
        case "bearer": return "粘贴 Bearer 令牌（如 Bearer eyJhbGciOi…）"
        case "api_key_header": return "粘贴请求头（如 X-API-Key: sk-xxxx）"
        case "oauth2": return "粘贴 OAuth2 Access Token（如 Bearer ya29.…）"
        default: return "粘贴 \(entry.authLabel) 凭证"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            headerRow

            if let err = vm.catalogErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.catalogErrorMessage = nil
                }
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    entrySummaryCard
                    if !entry.skills.isEmpty {
                        skillsCard
                    }
                    credentialForm
                    connectionTestRow
                }
                .padding(.bottom, 4)
            }

            footerRow
        }
        .padding(20)
        .frame(minWidth: 560, idealWidth: 640, maxWidth: 720, minHeight: 540, idealHeight: 640, maxHeight: 760)
        .onAppear {
            if ui.customName.isEmpty {
                ui.customName = entry.name
            }
            ui.addToGroup = vm.catalogTargetGroup != nil
            if ui.testResult == nil {
                ui.testResult = vm.catalogProbeResults[entry.id]
            }
        }
    }

    // MARK: - Header

    private var headerRow: some View {
        HStack(alignment: .top, spacing: 10) {
            ZStack {
                RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                    .fill(Color.orange.opacity(0.14))
                    .frame(width: 40, height: 40)
                Image(systemName: "lock.shield.fill")
                    .font(.title3)
                    .foregroundStyle(.orange)
            }
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 3) {
                Text("凭证接入「\(entry.name)」")
                    .font(.title3.bold())
                    .lineLimit(1)
                Text("\(entry.displayVendor) · \(entry.trustLabel) · \(entry.authLabel)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }

            Spacer(minLength: 8)

            Button("取消") {
                vm.closeCatalogInstallSheet()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            .keyboardShortcut(.cancelAction)
        }
    }

    // MARK: - Entry Summary

    private var entrySummaryCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !entry.summary.isEmpty {
                Text(entry.summary)
                    .font(.callout)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: 6) {
                Image(systemName: "link")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                Text(entry.endpointURL)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
            }

            HStack(spacing: 8) {
                statusChip(entry.healthLabel, tint: healthTint, icon: "waveform.path.ecg")
                statusChip(entry.latencyText, tint: .secondary, icon: "speedometer")
                if !entry.protocolVersion.isEmpty {
                    statusChip("A2A \(entry.protocolVersion)", tint: .secondary, icon: "point.3.connected.trianglepath.dotted")
                }
                if entry.isInstalled {
                    statusChip("已接入本地", tint: .green, icon: "checkmark.circle.fill")
                }
                Spacer(minLength: 0)
            }

            HStack(alignment: .top, spacing: 6) {
                Image(systemName: "info.circle.fill")
                    .font(.caption)
                    .foregroundStyle(.orange)
                Text(entry.authHint.isEmpty
                     ? "该条目声明需要 \(entry.authLabel)，请填写对应凭证；凭证仅发送到本机后端并以加密形式保存。"
                     : entry.authHint)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(9)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.orange.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(Color.orange.opacity(0.25), lineWidth: 1)
            )
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
        )
    }

    private var healthTint: Color {
        switch entry.healthStatus.lowercased() {
        case "healthy": return .green
        case "degraded": return .orange
        case "unreachable": return .red
        default: return .secondary
        }
    }

    private func statusChip(_ text: String, tint: Color, icon: String?) -> some View {
        HStack(spacing: 3) {
            if let icon {
                Image(systemName: icon)
                    .font(.system(size: 9, weight: .semibold))
            }
            Text(text)
                .font(.caption2.weight(.medium))
                .lineLimit(1)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(tint.opacity(0.12), in: Capsule())
        .foregroundStyle(tint)
    }

    // MARK: - Skills

    private var skillsCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "wrench.and.screwdriver.fill")
                    .font(.caption)
                    .foregroundStyle(.tint)
                Text("声明的 Skills（\(entry.skills.count)）")
                    .font(.callout.weight(.semibold))
                Spacer()
            }
            ForEach(entry.skills.prefix(5)) { skill in
                HStack(alignment: .top, spacing: 6) {
                    Text(skill.displayName)
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(AppTheme.subtleFill, in: Capsule())
                        .lineLimit(1)
                    if let desc = skill.description, !desc.isEmpty {
                        Text(desc)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                    Spacer(minLength: 0)
                }
            }
            if entry.skills.count > 5 {
                Text("另有 \(entry.skills.count - 5) 项技能，接入后可在 Agent 编辑页查看完整声明。")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
        )
    }

    // MARK: - Credential Form

    private var credentialForm: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "key.fill")
                    .font(.caption)
                    .foregroundStyle(.orange)
                Text("凭证与接入选项")
                    .font(.callout.weight(.semibold))
                Spacer()
            }

            VStack(alignment: .leading, spacing: 3) {
                Text("\(entry.authLabel) 凭证")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                SecureField(credentialPlaceholder, text: $ui.authHeader)
                    .textFieldStyle(.roundedBorder)
                Text("凭证仅随本次接入请求发送到本机后端，用于探测并调用远程 Agent；不会写入日志或明文落盘。")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }

            VStack(alignment: .leading, spacing: 3) {
                Text("本地显示名称")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                TextField("默认沿用目录名称「\(entry.name)」", text: $ui.customName)
                    .textFieldStyle(.roundedBorder)
            }

            HStack(alignment: .center, spacing: 12) {
                VStack(alignment: .leading, spacing: 3) {
                    Text("重复接入策略")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                    Picker("重复接入策略", selection: $ui.duplicatePolicy) {
                        Text("复用已接入的 Agent（推荐）").tag("reuse")
                        Text("创建独立副本").tag("create_copy")
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(width: 230)

                Spacer(minLength: 0)
            }

            if let group = vm.catalogTargetGroup {
                Toggle("接入后同时加入当前群聊「\(group.title)」", isOn: $ui.addToGroup)
                    .toggleStyle(.checkbox)
                    .font(.caption)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
        )
    }

    // MARK: - Connection Test

    private var connectionTestRow: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                AsyncActionButton(
                    isLoading: ui.isTesting,
                    loadingTitle: "测试中…",
                    spinnerTint: .accentColor
                ) {
                    runConnectionTest()
                } label: {
                    Label("测试连接", systemImage: "waveform.path.ecg")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .help("使用上方凭证实时探测远程 AgentCard，校验协议版本与连通性")

                Text("先测试连接可确认凭证有效，再执行一键接入。")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
                Spacer(minLength: 0)
            }

            if let result = ui.testResult {
                HStack(alignment: .top, spacing: 6) {
                    Image(systemName: result.healthy ? "checkmark.circle.fill" : "xmark.octagon.fill")
                        .font(.caption)
                        .foregroundStyle(result.healthy ? .green : .red)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(result.summaryText)
                            .font(.caption.weight(.medium))
                            .foregroundStyle(result.healthy ? Color.green : Color.red)
                            .fixedSize(horizontal: false, vertical: true)
                        if let name = result.cardName, !name.isEmpty {
                            Text("AgentCard：\(name)")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(9)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    (result.healthy ? Color.green : Color.red).opacity(0.07),
                    in: RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder((result.healthy ? Color.green : Color.red).opacity(0.25), lineWidth: 1)
                )
            }
        }
    }

    private func runConnectionTest() {
        guard !ui.isTesting else { return }
        let auth = trimmedAuth
        if entry.requiresAuth && auth.isEmpty {
            ui.testResult = CatalogProbeResult(
                entryID: entry.id,
                healthy: false,
                healthStatus: "unreachable",
                error: "请先填写 \(entry.authLabel)"
            )
            return
        }
        ui.isTesting = true
        ui.testResult = nil
        Task {
            let res = await vm.probeCatalogEntry(entry, authHeader: auth, silent: true)
            if let res {
                ui.testResult = res
            } else {
                ui.testResult = CatalogProbeResult(
                    entryID: entry.id,
                    healthy: false,
                    healthStatus: "unreachable",
                    error: "连接失败，请检查端点可达性与凭证是否正确"
                )
            }
            ui.isTesting = false
        }
    }

    // MARK: - Footer

    private var footerRow: some View {
        HStack(spacing: 10) {
            Text(needsCredential ? "请先填写 \(entry.authLabel) 凭证" : "快捷键：Esc 取消")
                .font(.caption)
                .foregroundStyle(needsCredential ? Color.orange : Color.secondary)

            Spacer(minLength: 8)

            Button("取消") {
                vm.closeCatalogInstallSheet()
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
            .disabled(isInstalling)

            AsyncActionButton(
                isLoading: isInstalling,
                loadingTitle: "接入中…",
                spinnerTint: .white,
                isDisabled: needsCredential || ui.isTesting
            ) {
                submitInstall()
            } label: {
                Label("一键接入", systemImage: "arrow.down.circle.fill")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 104))
            .keyboardShortcut(.return, modifiers: .command)
        }
    }

    private func submitInstall() {
        let convID = ui.addToGroup ? vm.catalogTargetGroup?.id : nil
        let auth = ui.authHeader
        let name = ui.customName
        let policy = ui.duplicatePolicy
        Task {
            let res = await vm.installCatalogEntry(
                entry,
                authHeader: auth,
                customName: name,
                duplicatePolicy: policy,
                addToConversationID: convID
            )
            if res != nil {
                vm.closeCatalogInstallSheet()
            }
        }
    }
}
