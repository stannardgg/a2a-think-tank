import SwiftUI

struct CatalogPublishSubmission: Sendable {
    let agentID: String
    let sourceID: String
    let slug: String
    let category: String
    let tags: [String]
    let vendor: String
    let trustLevel: String
}

@MainActor
private final class CatalogPublishUIState: ObservableObject {
    @Published var sources: [CatalogSourceModel] = []
    @Published var selectedSourceID: String = ""
    @Published var slug: String = ""
    @Published var category: String = ""
    @Published var tagsText: String = ""
    @Published var vendor: String = ""
    @Published var trustLevel: String = "verified"
    @Published var isLoadingSources: Bool = false
    @Published var isPublishing: Bool = false
    @Published var errorMessage: String? = nil
    @Published var result: CatalogPublishResponse? = nil
}

/// Publishes a hosted Agent as a Manifest v1 catalog entry so other users can discover and install it.
struct CatalogPublishSheetView: View {
    let agentID: String
    let agentName: String
    let agentDescription: String
    let loadSources: () async -> [CatalogSourceModel]
    let onPublish: (CatalogPublishSubmission) async throws -> CatalogPublishResponse
    let onClose: () -> Void

    @StateObject private var ui = CatalogPublishUIState()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            headerRow

            if let err = ui.errorMessage {
                InlineErrorBanner(message: err) {
                    ui.errorMessage = nil
                }
            }

            if let result = ui.result {
                successView(result)
            } else {
                formView
                footerRow
            }
        }
        .padding(20)
        .frame(minWidth: 520, idealWidth: 580, maxWidth: 640, minHeight: 470, idealHeight: 540, maxHeight: 640)
        .onAppear {
            Task { await loadSourceList() }
        }
    }

    private var headerRow: some View {
        HStack(alignment: .top, spacing: 10) {
            ZStack {
                RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                    .fill(Color.accentColor.opacity(0.14))
                    .frame(width: 38, height: 38)
                Image(systemName: "paperplane.fill")
                    .font(.title3)
                    .foregroundStyle(.tint)
            }
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 2) {
                Text(ui.result == nil ? "发布「\(agentName)」到目录" : "发布成功")
                    .font(.title3.bold())
                    .lineLimit(1)
                Text("生成 Manifest v1 目录条目，其他成员可在 Agent 市场中搜索并一键接入。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer(minLength: 8)

            if ui.result == nil {
                Button("取消", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .keyboardShortcut(.cancelAction)
            }
        }
    }

    // MARK: - Form

    private var formView: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        Image(systemName: ui.isLoadingSources ? "arrow.triangle.2.circlepath" : "building.2.fill")
                            .font(.caption)
                            .foregroundStyle(.tint)
                        Text("发布目标")
                            .font(.callout.weight(.semibold))
                        Spacer()
                        if ui.isLoadingSources {
                            Text("正在加载目录源…")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                    }

                    Picker("目标目录源", selection: $ui.selectedSourceID) {
                        Text("内置精选目录（默认）").tag("")
                        ForEach(ui.sources) { source in
                            Text("\(source.name)（\(source.sourceTypeLabel)）").tag(source.id)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .frame(maxWidth: .infinity, alignment: .leading)

                    if !agentDescription.isEmpty {
                        Text(agentDescription)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                        .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
                )

                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text("条目 Slug（可选）")
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                            TextField("留空自动根据 Agent 名称生成", text: $ui.slug)
                                .textFieldStyle(.roundedBorder)
                        }
                        VStack(alignment: .leading, spacing: 3) {
                            Text("分类（可选）")
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                            TextField("如 security / coding / data", text: $ui.category)
                                .textFieldStyle(.roundedBorder)
                        }
                    }

                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text("发布方（可选）")
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                            TextField("默认 ThinkTank", text: $ui.vendor)
                                .textFieldStyle(.roundedBorder)
                        }
                        VStack(alignment: .leading, spacing: 3) {
                            Text("信任级别")
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                            Picker("信任级别", selection: $ui.trustLevel) {
                                Text("已认证").tag("verified")
                                Text("社区").tag("community")
                                Text("未验证").tag("unverified")
                            }
                            .labelsHidden()
                            .pickerStyle(.menu)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(width: 140)
                    }

                    VStack(alignment: .leading, spacing: 3) {
                        Text("标签（可选，逗号或空格分隔）")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        TextField("如 security, audit, code-review", text: $ui.tagsText)
                            .textFieldStyle(.roundedBorder)
                    }

                    Text("发布后将写入该目录源的 Manifest v1，并自动附带 a2a、hosted 标签；已发布的条目可在 Agent 市场中查看。")
                        .font(.caption2)
                        .foregroundStyle(.tertiary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                        .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
                )
            }
            .padding(.bottom, 4)
        }
    }

    private var footerRow: some View {
        HStack(spacing: 10) {
            Text("快捷键：Esc 取消 · ⌘↵ 发布")
                .font(.caption)
                .foregroundStyle(.secondary)
            Spacer(minLength: 8)
            Button("取消", action: onClose)
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                .disabled(ui.isPublishing)
            AsyncActionButton(
                isLoading: ui.isPublishing,
                loadingTitle: "发布中…",
                spinnerTint: .white,
                isDisabled: ui.isLoadingSources
            ) {
                submitPublish()
            } label: {
                Label("发布到目录", systemImage: "paperplane.fill")
            }
            .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 104))
            .keyboardShortcut(.return, modifiers: .command)
        }
    }

    // MARK: - Success

    private func successView(_ result: CatalogPublishResponse) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "checkmark.seal.fill")
                    .font(.title2)
                    .foregroundStyle(.green)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text("「\(result.entry?.name ?? agentName)」已发布到目录")
                        .font(.headline)
                    if let manifest = result.manifest {
                        Text("目标目录「\(manifest.catalogName.isEmpty ? "默认源" : manifest.catalogName)」 · Manifest v\(manifest.schemaVersion) · 共 \(manifest.agents.count) 个条目")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.green.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                    .strokeBorder(Color.green.opacity(0.28), lineWidth: 1)
            )

            if let entry = result.entry {
                VStack(alignment: .leading, spacing: 6) {
                    publishDetailRow(label: "条目 Slug", value: entry.slug.isEmpty ? "—" : entry.slug)
                    publishDetailRow(label: "信任级别", value: entry.trustLabel)
                    publishDetailRow(label: "分类", value: entry.displayCategory)
                    publishDetailRow(label: "标签", value: entry.tags.isEmpty ? "—" : entry.tags.joined(separator: " · "))
                    publishDetailRow(label: "远端入口", value: entry.endpointURL.isEmpty ? "—" : entry.endpointURL)
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AppTheme.cardSurface, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                        .strokeBorder(AppTheme.Border.hairline, lineWidth: 1)
                )
            }

            Text("其他成员可在「Agent 市场」中搜索该 Agent 并一键接入（托管 Agent 条目接入时需要 Bearer 本地访问令牌）。")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            HStack {
                Spacer()
                Button("完成", action: onClose)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 74))
                    .keyboardShortcut(.cancelAction)
            }
        }
    }

    private func publishDetailRow(label: String, value: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Text(label)
                .font(.caption)
                .foregroundStyle(.secondary)
                .frame(width: 68, alignment: .leading)
            Text(value)
                .font(.caption.monospaced())
                .foregroundStyle(.primary)
                .lineLimit(1)
                .truncationMode(.middle)
                .textSelection(.enabled)
            Spacer(minLength: 0)
        }
    }

    // MARK: - Actions

    private func loadSourceList() async {
        guard !ui.isLoadingSources else { return }
        ui.isLoadingSources = true
        let sources = await loadSources()
        ui.sources = sources
        ui.isLoadingSources = false
    }

    private func submitPublish() {
        guard !ui.isPublishing else { return }
        let submission = CatalogPublishSubmission(
            agentID: agentID,
            sourceID: ui.selectedSourceID,
            slug: ui.slug,
            category: ui.category,
            tags: Self.parseTags(ui.tagsText),
            vendor: ui.vendor,
            trustLevel: ui.trustLevel
        )
        ui.isPublishing = true
        ui.errorMessage = nil
        let publish = onPublish
        Task {
            do {
                let res = try await publish(submission)
                ui.result = res
            } catch {
                ui.errorMessage = "发布到目录失败：\(error.localizedDescription)"
            }
            ui.isPublishing = false
        }
    }

    /// Splits a raw tag input on commas (ASCII / full-width), semicolons and whitespace.
    static func parseTags(_ raw: String) -> [String] {
        var seen = Set<String>()
        var result: [String] = []
        let separators = CharacterSet(charactersIn: ",，;；、 \t\n")
        for part in raw.components(separatedBy: separators) {
            let tag = part.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !tag.isEmpty else { continue }
            let key = tag.lowercased()
            if seen.insert(key).inserted {
                result.append(tag)
            }
        }
        return result
    }
}
