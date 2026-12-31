import AppKit
import SwiftUI

@MainActor
final class GlobalSkillsUIState: ObservableObject {
    @Published var searchText: String = ""
    @Published var overwriteOnSync: Bool = false
    @Published var inspectingSkillID: String?
    @Published var inspectingDetail: GlobalSkillDetailModel?
    @Published var isLoadingDetail: Bool = false
    @Published var detailError: String?
}

struct GlobalSkillsSettingsView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = GlobalSkillsUIState()

    private var filteredSkills: [GlobalSkillModel] {
        let query = ui.searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !query.isEmpty else { return vm.globalSkills }
        return vm.globalSkills.filter { sk in
            sk.id.lowercased().contains(query) ||
            sk.name.lowercased().contains(query) ||
            sk.description.lowercased().contains(query)
        }
    }

    private var isUsingCustomDir: Bool {
        !vm.globalSkillsDir.isEmpty &&
        !vm.defaultGlobalSkillsDir.isEmpty &&
        vm.globalSkillsDir != vm.defaultGlobalSkillsDir
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            // Directory configuration & sync header
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Image(systemName: "folder.badge.gearshape")
                        .foregroundStyle(Color.accentColor)
                    Text("全局 Skills 目录")
                        .font(.callout.weight(.semibold))
                    if isUsingCustomDir {
                        StatusPill(text: "自定义路径", color: .orange)
                    } else {
                        StatusPill(text: "默认应用目录", color: .accentColor)
                    }
                    Spacer()
                    Text("已安装 \(vm.globalSkills.count) 个")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                }

                Text(vm.globalSkillsDir.isEmpty ? "加载中…" : vm.globalSkillsDir)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .lineLimit(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))

                HStack(spacing: 8) {
                    Button {
                        openSkillsFolderInFinder()
                    } label: {
                        Label("在 Finder 打开", systemImage: "folder")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .disabled(vm.globalSkillsDir.isEmpty)

                    Button {
                        chooseCustomSkillsDirectory()
                    } label: {
                        Label("更改目录…", systemImage: "folder.badge.plus")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                    if isUsingCustomDir {
                        Button("恢复默认") {
                            Task { _ = await vm.updateGlobalSkillsDir("") }
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    }

                    Spacer()

                    AsyncActionButton(
                        isLoading: vm.isLoadingGlobalSkills,
                        loadingTitle: "扫描中…",
                        spinnerTint: .accentColor
                    ) {
                        Task { await vm.refreshGlobalSkills(forceRescan: true) }
                    } label: {
                        Label("重新扫描", systemImage: "arrow.clockwise")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }

                if vm.antigravitySkillsAvailable {
                    Divider()
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("从本机 Antigravity 同步")
                                .font(.caption.weight(.semibold))
                            Text("源目录：\(vm.antigravitySkillsDir)（默认跳过 design-taste-frontend）")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                        Spacer()
                        Toggle("覆盖同名", isOn: $ui.overwriteOnSync)
                            .toggleStyle(.checkbox)
                            .font(.caption)
                        AsyncActionButton(
                            isLoading: vm.isSyncingGlobalSkills,
                            loadingTitle: "同步中…",
                            spinnerTint: .white
                        ) {
                            Task {
                                _ = await vm.syncGlobalSkillsFromAntigravity(
                                    overwrite: ui.overwriteOnSync,
                                    exclude: ["design-taste-frontend"]
                                )
                            }
                        } label: {
                            Label("同步技能", systemImage: "arrow.triangle.2.circlepath")
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                    }
                }
            }
            .padding(12)
            .background(AppTheme.subtleFill.opacity(0.65), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
            )

            // Search bar
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .foregroundStyle(.secondary)
                TextField("搜索已安装的全局 Skills（名称、ID 或触发描述）", text: $ui.searchText)
                    .textFieldStyle(.plain)
                if !ui.searchText.isEmpty {
                    Button {
                        ui.searchText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))

            // Installed skills list
            if vm.globalSkills.isEmpty && !vm.isLoadingGlobalSkills {
                VStack(spacing: 8) {
                    Image(systemName: "sparkles.rectangle.stack")
                        .font(.title2)
                        .foregroundStyle(.secondary)
                    Text("当前全局 Skills 目录为空")
                        .font(.callout.weight(.medium))
                    Text("将包含 SKILL.md 的技能文件夹放入该目录，或点击上方「同步技能」导入后，即可在各专家 Agent 的「工具与技能」中按需勾选装备。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: 420)
                }
                .frame(maxWidth: .infinity, minHeight: 180)
            } else if filteredSkills.isEmpty {
                VStack(spacing: 6) {
                    Text("未找到匹配「\(ui.searchText)」的技能")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, minHeight: 160)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 6) {
                        ForEach(filteredSkills) { skill in
                            Button {
                                openSkillDetail(skill.id)
                            } label: {
                                skillRow(skill)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.vertical, 2)
                }
                .frame(minHeight: 220, maxHeight: 320)
            }

            Text("提示：各托管专家可在「编辑 Agent → 工具与技能」中自由勾选要装备的全局 Skills。开启工具的专家会按需渐进式加载 SKILL.md 与附属文件；纯对话专家会自动按预算内联指令。")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
        .sheet(isPresented: Binding(
            get: { ui.inspectingSkillID != nil },
            set: { if !$0 { ui.inspectingSkillID = nil; ui.inspectingDetail = nil; ui.detailError = nil } }
        )) {
            GlobalSkillDetailSheet(
                skillID: ui.inspectingSkillID ?? "",
                detail: ui.inspectingDetail,
                isLoading: ui.isLoadingDetail,
                errorMessage: ui.detailError,
                onClose: {
                    ui.inspectingSkillID = nil
                    ui.inspectingDetail = nil
                    ui.detailError = nil
                }
            )
        }
    }

    private func skillRow(_ skill: GlobalSkillModel) -> some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(skill.name)
                        .font(.callout.weight(.semibold))
                        .foregroundStyle(.primary)
                    if skill.name.lowercased() != skill.id.lowercased() {
                        Text(skill.id)
                            .font(.system(.caption2, design: .monospaced))
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.accentColor.opacity(0.12), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
                            .foregroundStyle(.secondary)
                    }
                    if skill.hasScripts {
                        StatusPill(text: "scripts", color: .blue)
                    }
                    if skill.hasReferences {
                        StatusPill(text: "references", color: .purple)
                    }
                    Spacer()
                    if skill.fileCount > 0 {
                        Text("+\(skill.fileCount) 文件")
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.tertiary)
                    }
                    Text(ByteCountFormatter.string(fromByteCount: skill.sizeBytes, countStyle: .file))
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.tertiary)
                }

                Text(skill.description.isEmpty ? "（无触发描述）" : skill.description)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }

            Image(systemName: "chevron.right")
                .font(.caption)
                .foregroundStyle(.tertiary)
                .padding(.top, 4)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(AppTheme.subtleFill.opacity(0.55), in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
        )
        .contentShape(Rectangle())
    }

    private func openSkillsFolderInFinder() {
        let trimmed = vm.globalSkillsDir.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        NSWorkspace.shared.open(URL(fileURLWithPath: trimmed, isDirectory: true))
    }

    private func chooseCustomSkillsDirectory() {
        let panel = NSOpenPanel()
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.prompt = "选择全局 Skills 目录"
        if !vm.globalSkillsDir.isEmpty {
            panel.directoryURL = URL(fileURLWithPath: vm.globalSkillsDir, isDirectory: true)
        }
        if panel.runModal() == .OK, let url = panel.url {
            Task { _ = await vm.updateGlobalSkillsDir(url.path) }
        }
    }

    private func openSkillDetail(_ id: String) {
        ui.inspectingSkillID = id
        ui.inspectingDetail = nil
        ui.detailError = nil
        ui.isLoadingDetail = true
        Task {
            defer { ui.isLoadingDetail = false }
            do {
                ui.inspectingDetail = try await vm.fetchGlobalSkillDetail(id: id)
            } catch {
                ui.detailError = "读取 Skill 详情失败: \(error.localizedDescription)"
            }
        }
    }
}

private struct GlobalSkillDetailSheet: View {
    let skillID: String
    let detail: GlobalSkillDetailModel?
    let isLoading: Bool
    let errorMessage: String?
    let onClose: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(detail?.name ?? skillID)
                        .font(.title3.bold())
                    Text(detail?.dirPath ?? "")
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                Spacer()
                if let dirPath = detail?.dirPath, !dirPath.isEmpty {
                    Button {
                        NSWorkspace.shared.open(URL(fileURLWithPath: dirPath, isDirectory: true))
                    } label: {
                        Label("打开目录", systemImage: "folder")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }
                Button("关闭", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .keyboardShortcut(.cancelAction)
            }

            Divider()

            if isLoading {
                ProgressView("加载 SKILL.md 中…")
                    .frame(maxWidth: .infinity, minHeight: 260)
            } else if let errorMessage {
                InlineErrorBanner(message: errorMessage, onDismiss: {})
                Spacer()
            } else if let detail {
                if !detail.files.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("目录文件（\(detail.files.count) 个）")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                ForEach(detail.files.prefix(30), id: \.self) { rel in
                                    Text(rel)
                                        .font(.system(.caption2, design: .monospaced))
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 3)
                                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
                                }
                                if detail.files.count > 30 {
                                    Text("…共 \(detail.files.count) 个")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }

                ScrollView {
                    Text(detail.content)
                        .font(.system(size: 12, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                }
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
            }
        }
        .padding(20)
        .frame(minWidth: 560, idealWidth: 660, maxWidth: 780, minHeight: 440, idealHeight: 540, maxHeight: 680)
    }
}
