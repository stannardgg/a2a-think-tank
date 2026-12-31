import AppKit
import SwiftUI

struct AgentFormSubmission: Sendable {
    let editingID: String?
    let agentType: String
    let role: String
    let name: String
    let avatar: String
    let description: String
    let systemPrompt: String
    let modelProvider: String
    let modelBaseURL: String
    let modelAPIKey: String
    let clearModelAPIKey: Bool
    let modelName: String
    let harnessConfig: HarnessConfigModel?
    let skills: [AgentSkillModel]?
    let globalSkills: [String]?
    let endpointURL: String
    let authHeader: String
    let inputModes: [String]
}

@MainActor
final class AgentFormState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var agentType: String
    @Published var role: String
    @Published var name: String
    @Published var avatar: String
    @Published var description: String
    @Published var systemPrompt: String
    @Published var modelProvider: String
    @Published var modelBaseURL: String
    @Published var modelAPIKey: String
    @Published var clearModelAPIKey: Bool = false
    @Published var modelName: String
    @Published var endpointURL: String
    @Published var authHeader: String
    @Published var supportsImages: Bool
    @Published var supportsDocuments: Bool

    // Declared A2A Skills
    @Published var skills: [AgentSkillModel]
    @Published var newSkillID: String = ""
    @Published var newSkillName: String = ""
    @Published var newSkillDescription: String = ""

    // Equipped Global Skills (SKILL.md packages from global skills directory)
    @Published var selectedGlobalSkills: Set<String>
    @Published var globalSkillSearchText: String = ""
    @Published var showOnlySelectedGlobalSkills: Bool = false

    // Harness configuration fields
    @Published var harnessEnabled: Bool
    @Published var harnessApprovalPolicy: String
    @Published var harnessWorkingDir: String
    @Published var harnessMaxSteps: Int
    @Published var harnessCommandTimeoutSec: Int
    @Published var toolGroupShell: Bool
    @Published var toolGroupFilesystem: Bool
    @Published var toolGroupMacOS: Bool
    @Published var toolGroupGUI: Bool
    @Published var toolGroupA2A: Bool
    @Published var toolGroupQA: Bool
    @Published var toolGroupMaintenance: Bool

    @Published var isProbing: Bool = false
    @Published var probeStatus: String?
    @Published var isTestingConnection: Bool = false
    @Published var connectionResult: ConnectionTestResult?

    let editingID: String?
    let hasExistingModelAPIKey: Bool

    init(agent: AgentModel?) {
        self.editingID = agent?.id
        self.hasExistingModelAPIKey = agent?.hasModelAPIKey ?? false
        self.agentType = agent?.type ?? "hosted"
        self.role = (agent?.role.isEmpty == false) ? (agent?.role ?? "specialist") : "specialist"
        self.name = agent?.name ?? ""
        self.avatar = agent?.avatar ?? (agent?.type == "remote" ? "globe.asia.australia.fill" : "brain.head.profile")
        self.description = agent?.description ?? ""
        self.systemPrompt = agent?.systemPrompt ?? ""
        self.skills = agent?.skills ?? []
        self.selectedGlobalSkills = Set(agent?.globalSkills ?? [])
        if let agent {
            if !agent.modelProvider.isEmpty {
                self.modelProvider = agent.modelProvider
            } else if !agent.modelBaseURL.isEmpty || agent.hasModelAPIKey {
                self.modelProvider = "custom"
            } else {
                self.modelProvider = ""
            }
        } else {
            self.modelProvider = ""
        }
        self.modelBaseURL = agent?.modelBaseURL ?? ""
        self.modelAPIKey = ""
        self.modelName = agent?.modelName ?? ""
        self.endpointURL = agent?.endpointURL ?? ""
        self.authHeader = ""
        self.supportsImages = agent?.supportsImages ?? true
        self.supportsDocuments = agent?.supportsDocuments ?? true

        let hc = agent?.harnessConfig ?? HarnessConfigModel.defaultConfig
        self.harnessEnabled = hc.enabled
        self.harnessApprovalPolicy = hc.approvalPolicy.isEmpty ? "ask_writes" : hc.approvalPolicy
        self.harnessWorkingDir = hc.workingDir
        self.harnessMaxSteps = hc.maxSteps > 0 ? hc.maxSteps : 15
        self.harnessCommandTimeoutSec = hc.commandTimeoutSec > 0 ? hc.commandTimeoutSec : 60
        let groupSet = Set(hc.toolGroups.isEmpty ? ["shell", "filesystem", "macos", "gui"] : hc.toolGroups)
        self.toolGroupShell = groupSet.contains("shell")
        self.toolGroupFilesystem = groupSet.contains("filesystem")
        self.toolGroupMacOS = groupSet.contains("macos")
        self.toolGroupGUI = groupSet.contains("gui")
        self.toolGroupA2A = groupSet.contains("a2a")
        self.toolGroupQA = groupSet.contains("qa")
        self.toolGroupMaintenance = groupSet.contains("maintenance")
    }

    func addSkill() {
        let trimmedID = newSkillID.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedName = newSkillName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedID.isEmpty || !trimmedName.isEmpty else { return }
        let finalID = trimmedID.isEmpty ? trimmedName.lowercased().replacingOccurrences(of: " ", with: "_") : trimmedID
        let finalName = trimmedName.isEmpty ? finalID : trimmedName
        guard !skills.contains(where: { $0.id == finalID }) else { return }
        skills.append(AgentSkillModel(
            id: finalID,
            name: finalName,
            description: newSkillDescription.trimmingCharacters(in: .whitespacesAndNewlines),
            tags: nil,
            examples: nil
        ))
        newSkillID = ""
        newSkillName = ""
        newSkillDescription = ""
    }

    func removeSkill(_ id: String) {
        skills.removeAll { $0.id == id }
    }

    func toggleGlobalSkill(_ id: String) {
        if selectedGlobalSkills.contains(id) {
            selectedGlobalSkills.remove(id)
        } else {
            selectedGlobalSkills.insert(id)
        }
    }

    func selectGlobalSkills(_ ids: [String]) {
        selectedGlobalSkills.formUnion(ids)
    }

    func clearGlobalSkills() {
        selectedGlobalSkills.removeAll()
    }

    var builtInputModes: [String] {
        var modes = ["text/plain"]
        if supportsImages {
            modes.append("image/*")
        }
        if supportsDocuments {
            modes.append("text/*")
            modes.append("application/pdf")
            modes.append("application/json")
        }
        return modes
    }

    func applyProviderPreset(_ provider: String) {
        connectionResult = nil
        switch provider {
        case "mock":
            modelBaseURL = ""
            modelName = ""
            modelAPIKey = ""
        case "":
            modelBaseURL = ""
            modelAPIKey = ""
        default:
            if let preset = LLMProviderPreset.find(provider), !preset.defaultBaseURL.isEmpty {
                modelBaseURL = preset.defaultBaseURL
                modelName = preset.defaultModel
            }
        }
    }

    func buildSubmission() -> AgentFormSubmission {
        let shouldClearKey = clearModelAPIKey || (modelProvider.isEmpty && hasExistingModelAPIKey)
        var groups: [String] = []
        if toolGroupShell { groups.append("shell") }
        if toolGroupFilesystem { groups.append("filesystem") }
        if toolGroupMacOS { groups.append("macos") }
        if toolGroupGUI { groups.append("gui") }
        if toolGroupA2A { groups.append("a2a") }
        if toolGroupQA { groups.append("qa") }
        if toolGroupMaintenance { groups.append("maintenance") }
        if groups.isEmpty {
            groups = ["shell", "filesystem", "macos", "gui"]
        }
        let harnessCfg: HarnessConfigModel? = agentType == "hosted" ? HarnessConfigModel(
            enabled: harnessEnabled,
            approvalPolicy: harnessApprovalPolicy,
            workingDir: harnessWorkingDir.trimmingCharacters(in: .whitespacesAndNewlines),
            maxSteps: harnessMaxSteps,
            commandTimeoutSec: harnessCommandTimeoutSec,
            toolGroups: groups
        ) : nil

        return AgentFormSubmission(
            editingID: editingID,
            agentType: agentType,
            role: role,
            name: name,
            avatar: avatar,
            description: description,
            systemPrompt: systemPrompt,
            modelProvider: modelProvider,
            modelBaseURL: modelProvider.isEmpty || modelProvider == "mock" ? "" : modelBaseURL,
            modelAPIKey: modelProvider.isEmpty || modelProvider == "mock" ? "" : modelAPIKey,
            clearModelAPIKey: shouldClearKey && modelAPIKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            modelName: modelProvider == "mock" ? "" : modelName,
            harnessConfig: harnessCfg,
            skills: agentType == "hosted" ? skills : nil,
            globalSkills: agentType == "hosted" ? Array(selectedGlobalSkills).sorted() : nil,
            endpointURL: endpointURL,
            authHeader: authHeader,
            inputModes: builtInputModes
        )
    }
}

@MainActor
private final class AgentFormUIState: ObservableObject {
    @Published var showPublishSheet: Bool = false
}

struct AgentFormView: View {
    @StateObject private var form: AgentFormState
    @StateObject private var ui = AgentFormUIState()
    let availableGlobalSkills: [GlobalSkillModel]
    let onRefreshGlobalSkills: () -> Void
    let isSaving: Bool
    let errorMessage: String?
    let onDismissError: () -> Void
    let onDiscover: (String, String) async throws -> DiscoverAgentResponse
    let onCancel: () -> Void
    let onSave: (AgentFormSubmission) -> Void
    let onOpenCatalog: (() -> Void)?
    let onLoadCatalogSources: (() async -> [CatalogSourceModel])?
    let onPublishToCatalog: ((CatalogPublishSubmission) async throws -> CatalogPublishResponse)?

    init(
        agent: AgentModel?,
        availableGlobalSkills: [GlobalSkillModel] = [],
        onRefreshGlobalSkills: @escaping () -> Void = {},
        isSaving: Bool = false,
        errorMessage: String? = nil,
        onDismissError: @escaping () -> Void = {},
        onDiscover: @escaping (String, String) async throws -> DiscoverAgentResponse,
        onCancel: @escaping () -> Void,
        onSave: @escaping (AgentFormSubmission) -> Void,
        onOpenCatalog: (() -> Void)? = nil,
        onLoadCatalogSources: (() async -> [CatalogSourceModel])? = nil,
        onPublishToCatalog: ((CatalogPublishSubmission) async throws -> CatalogPublishResponse)? = nil
    ) {
        _form = StateObject(wrappedValue: AgentFormState(agent: agent))
        self.availableGlobalSkills = availableGlobalSkills
        self.onRefreshGlobalSkills = onRefreshGlobalSkills
        self.isSaving = isSaving
        self.errorMessage = errorMessage
        self.onDismissError = onDismissError
        self.onDiscover = onDiscover
        self.onCancel = onCancel
        self.onSave = onSave
        self.onOpenCatalog = onOpenCatalog
        self.onLoadCatalogSources = onLoadCatalogSources
        self.onPublishToCatalog = onPublishToCatalog
    }

    private var canSave: Bool {
        !isSaving &&
        !form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        (form.agentType != "remote" || !form.endpointURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(form.editingID == nil ? "新增 Agent" : "编辑 Agent")
                    .font(.title2.bold())
                Spacer()
                if form.editingID == nil {
                    Picker("Agent 类型", selection: $form.agentType) {
                        Text("平台托管").tag("hosted")
                        Text("外部远程 A2A").tag("remote")
                    }
                    .labelsHidden()
                    .pickerStyle(.segmented)
                    .frame(width: 220)
                }
            }

            if let errorMessage {
                InlineErrorBanner(message: errorMessage, onDismiss: onDismissError)
            }

            if form.agentType == "hosted" {
                Picker("", selection: $form.selectedTab) {
                    Text("基础与人设").tag(0)
                    Text("模型与 API").tag(1)
                    Text("工具与技能 (\(form.selectedGlobalSkills.count + form.skills.count))").tag(2)
                }
                .pickerStyle(.segmented)
                .labelsHidden()

                if form.selectedTab == 0 {
                    hostedBasicTab
                } else if form.selectedTab == 1 {
                    hostedModelTab
                } else {
                    hostedToolsAndSkillsTab
                }
            } else {
                remoteFormBody
            }

            HStack {
                Text("快捷键：⌘↵ 保存 · Esc 取消")
                    .font(.caption)
                    .foregroundStyle(.tertiary)
                Spacer()
                Button("取消", action: onCancel)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                    .keyboardShortcut(.cancelAction)
                    .disabled(isSaving)

                AsyncActionButton(
                    isLoading: isSaving,
                    loadingTitle: "保存中…",
                    spinnerTint: .white,
                    isDisabled: !canSave
                ) {
                    onSave(form.buildSubmission())
                } label: {
                    Text("保存")
                }
                .keyboardShortcut(.return, modifiers: .command)
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 74))
            }
        }
        .padding(20)
        .frame(minWidth: 560, idealWidth: 640, maxWidth: 740, minHeight: 500, idealHeight: 620, maxHeight: 760)
        .sheet(isPresented: $ui.showPublishSheet) {
            if let onPublishToCatalog {
                CatalogPublishSheetView(
                    agentID: form.editingID ?? "",
                    agentName: form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "未命名 Agent" : form.name,
                    agentDescription: form.description,
                    loadSources: { await onLoadCatalogSources?() ?? [] },
                    onPublish: onPublishToCatalog,
                    onClose: { ui.showPublishSheet = false }
                )
            }
        }
    }

    // MARK: - Hosted Tab 0: Basic Info + Visual Avatar Grid + System Prompt

    private var hostedBasicTab: some View {
        Form {
            Section("基本信息") {
                TextField("名称（如：系统架构师）", text: $form.name)

                Picker("角色定位", selection: $form.role) {
                    Text("专家 Agent").tag("specialist")
                    Text("总控编排 Agent").tag("orchestrator")
                }

                TextField("简介（一句话说明职责与专长）", text: $form.description)

                avatarPickerGrid
            }

            Section("System Prompt（人设与核心指令）") {
                TextEditor(text: $form.systemPrompt)
                    .font(.body)
                    .frame(minHeight: 120)
            }

            Section("多模态能力（写入 A2A Agent Card）") {
                Toggle("支持图片输入 (image/*)", isOn: $form.supportsImages)
                Toggle("支持文档与代码附件 (text/*, PDF, JSON)", isOn: $form.supportsDocuments)
            }

            if form.editingID != nil, onPublishToCatalog != nil {
                Section("目录发布") {
                    HStack(alignment: .center, spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("发布到 Agent 市场目录")
                                .font(.callout.weight(.medium))
                            Text("生成 Manifest v1 目录条目，供其他成员搜索并一键接入。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 8)
                        Button {
                            ui.showPublishSheet = true
                        } label: {
                            Label("发布到目录", systemImage: "paperplane.fill")
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                        .help("把当前托管 Agent 反向发布为远程 Agent 目录条目")
                    }
                }
            }
        }
        .formStyle(.grouped)
    }

    // MARK: - Hosted Tab 1: Model & API + Connectivity Test

    private var hostedModelTab: some View {
        Form {
            Section("独立模型与 API 配置") {
                Picker("模型供应商", selection: $form.modelProvider) {
                    Text("跟随全局默认设置").tag("")
                    Divider()
                    ForEach(LLMProviderPreset.all) { preset in
                        Text(preset.displayName).tag(preset.id)
                    }
                }
                .onChange(of: form.modelProvider) { _, newVal in
                    form.applyProviderPreset(newVal)
                }

                if form.modelProvider.isEmpty {
                    TextField("覆盖模型名称（可选，留空继承全局）", text: $form.modelName)
                    Text("将使用「全局设置」中的 API Base URL 与 API Key。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else if form.modelProvider == "mock" {
                    Text("此 Agent 将独立使用本地 Mock 响应，无需配置 API Key。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else {
                    let preset = LLMProviderPreset.find(form.modelProvider)
                    TextField("API Base URL", text: $form.modelBaseURL)
                        .onChange(of: form.modelBaseURL) { _, _ in form.connectionResult = nil }
                    TextField("模型名称（如 deepseek-chat / gpt-4o）", text: $form.modelName)
                    if let models = preset?.suggestedModels, !models.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                Text("常用模型:")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                ForEach(models, id: \.self) { model in
                                    Button(model) {
                                        form.modelName = model
                                    }
                                    .buttonStyle(
                                        InteractivePillButtonStyle(
                                            tint: .accentColor,
                                            isEmphasized: form.modelName == model,
                                            horizontalPadding: 8,
                                            verticalPadding: 3
                                        )
                                    )
                                    .font(.caption)
                                }
                            }
                        }
                    }
                    SecureField(
                        form.hasExistingModelAPIKey && !form.clearModelAPIKey
                            ? "已单独配置 API Key（留空保持不变）"
                            : "请输入该 Agent 专属 API Key",
                        text: $form.modelAPIKey
                    )
                    .onChange(of: form.modelAPIKey) { _, _ in form.connectionResult = nil }

                    if let hint = preset?.hint {
                        Text(hint)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if form.hasExistingModelAPIKey && form.modelAPIKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Toggle("清除已保存的专属 API Key", isOn: $form.clearModelAPIKey)
                            .font(.caption)
                    }

                    HStack(spacing: 10) {
                        AsyncActionButton(
                            isLoading: form.isTestingConnection,
                            loadingTitle: "测试中…",
                            spinnerTint: .accentColor
                        ) {
                            testModelConnection()
                        } label: {
                            Label("测试连接", systemImage: "network")
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))

                        if let res = form.connectionResult {
                            Label(res.message, systemImage: res.success ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundStyle(res.success ? .green : .red)
                                .lineLimit(2)
                        }
                    }
                }
            }
        }
        .formStyle(.grouped)
    }

    // MARK: - Hosted Tab 2: Harness Tools & A2A Skills

    private var hostedToolsAndSkillsTab: some View {
        Form {
            Section("本机操作与 A2A 编排（Agent Harness）") {
                Toggle("启用工具执行（允许调用本机工具或调度其他 A2A 专家）", isOn: $form.harnessEnabled)

                if form.harnessEnabled {
                    Picker("安全确认策略", selection: $form.harnessApprovalPolicy) {
                        Text("分级确认（只读/截屏/A2A 派单自动，写入/命令/桌面操控需确认）").tag("ask_writes")
                        Text("严格逐次确认（所有工具调用均需确认）").tag("always_ask")
                        Text("全自动执行（内置高危命令拦截 + 随时可停止）").tag("auto")
                    }

                    VStack(alignment: .leading, spacing: 6) {
                        Text("允许使用的工具能力")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Toggle("A2A 多 Agent 编排与协议校验", isOn: $form.toolGroupA2A)
                        Toggle("QA 证据链缺陷上报（确定性核验）", isOn: $form.toolGroupQA)
                        Toggle("沙箱缓存巡检与安全清理（maintenance）", isOn: $form.toolGroupMaintenance)
                        Toggle("终端 Shell 命令（run_shell）", isOn: $form.toolGroupShell)
                        Toggle("本地文件读写与搜索", isOn: $form.toolGroupFilesystem)
                        Toggle("macOS 应用与 AppleScript 控制", isOn: $form.toolGroupMacOS)
                        Toggle("屏幕截图与键鼠桌面控制", isOn: $form.toolGroupGUI)
                    }

                    HStack {
                        TextField("默认工作目录（留空则为用户主目录 ~）", text: $form.harnessWorkingDir)
                        Button("选择目录…") {
                            pickWorkingDirectory()
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    }

                    Stepper("单轮最大执行步数：\(form.harnessMaxSteps) 步", value: $form.harnessMaxSteps, in: 1...40)
                    Stepper("单次命令超时：\(form.harnessCommandTimeoutSec) 秒", value: $form.harnessCommandTimeoutSec, in: 10...7200, step: 30)
                    Text("所有 Agent 单次任务默认等待时间上限为 2 小时（7200 秒）；超时时自动兜底输出已处理结果并保存断点，输入「继续」即可恢复。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }

            Section("全局 Skills 装备（已选 \(form.selectedGlobalSkills.count) / \(availableGlobalSkills.count)）") {
                globalSkillsSelectionSection
            }

            Section("A2A 声明技能（用于主持人自动分诊与 Agent Card）") {
                if !form.skills.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(form.skills) { sk in
                            HStack(alignment: .top, spacing: 8) {
                                Text(sk.name.isEmpty ? sk.id : sk.name)
                                    .font(.caption.weight(.semibold))
                                Text(sk.id)
                                    .font(.system(.caption2, design: .monospaced))
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .background(Color.accentColor.opacity(0.12), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
                                    .foregroundStyle(.secondary)
                                if !sk.description.isEmpty {
                                    Text(sk.description)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                                Spacer()
                                Button(role: .destructive) {
                                    form.removeSkill(sk.id)
                                } label: {
                                    Image(systemName: "trash")
                                        .font(.caption)
                                }
                                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, isDestructive: true))
                                .accessibilityLabel("删除技能 \(sk.name)")
                                .help("删除该技能")
                            }
                        }
                    }
                }

                HStack(spacing: 6) {
                    TextField("Skill ID（如 api_contract_test）", text: $form.newSkillID)
                        .onSubmit { form.addSkill() }
                    TextField("中文名称", text: $form.newSkillName)
                        .frame(width: 120)
                        .onSubmit { form.addSkill() }
                    Button("添加") {
                        form.addSkill()
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    .disabled(form.newSkillID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
                              form.newSkillName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                TextField("Skill 描述（可选，按回车直接添加）", text: $form.newSkillDescription)
                    .onSubmit { form.addSkill() }
            }
        }
        .formStyle(.grouped)
    }

    private var filteredAvailableGlobalSkills: [GlobalSkillModel] {
        let q = form.globalSkillSearchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return availableGlobalSkills.filter { sk in
            if form.showOnlySelectedGlobalSkills && !form.selectedGlobalSkills.contains(sk.id) {
                return false
            }
            guard !q.isEmpty else { return true }
            return sk.id.lowercased().contains(q) ||
                sk.name.lowercased().contains(q) ||
                sk.description.lowercased().contains(q)
        }
    }

    private var missingSelectedGlobalSkills: [String] {
        let installedIDs = Set(availableGlobalSkills.map(\.id))
        return form.selectedGlobalSkills.filter { !installedIDs.contains($0) }.sorted()
    }

    @ViewBuilder
    private var globalSkillsSelectionSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: form.harnessEnabled ? "bolt.badge.checkmark" : "doc.text")
                    .foregroundStyle(form.harnessEnabled ? Color.accentColor : .orange)
                Text(
                    form.harnessEnabled
                        ? "渐进式按需加载：仅注入已选技能索引，对话中按需调用免审批只读工具加载完整 SKILL.md 与附属文档。"
                        : "纯对话内联模式：已选技能的 SKILL.md 将按预算（24,000 字）直接注入 System Prompt；勾选多项时建议开启上方工具执行。"
                )
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            }

            if !missingSelectedGlobalSkills.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("以下已选技能在当前全局目录中未找到（可能已移除）：")
                        .font(.caption2)
                        .foregroundStyle(.orange)
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 6) {
                            ForEach(missingSelectedGlobalSkills, id: \.self) { staleID in
                                HStack(spacing: 4) {
                                    Text(staleID)
                                        .font(.system(.caption2, design: .monospaced))
                                    Button {
                                        form.toggleGlobalSkill(staleID)
                                    } label: {
                                        Image(systemName: "xmark.circle.fill")
                                            .font(.caption2)
                                    }
                                    .buttonStyle(.plain)
                                    .help("移除失效技能引用")
                                }
                                .padding(.horizontal, 7)
                                .padding(.vertical, 3)
                                .background(Color.orange.opacity(0.14), in: Capsule())
                                .foregroundStyle(.orange)
                            }
                        }
                    }
                }
            }

            HStack(spacing: 8) {
                HStack(spacing: 6) {
                    Image(systemName: "magnifyingglass")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    TextField("搜索全局 Skills…", text: $form.globalSkillSearchText)
                        .textFieldStyle(.plain)
                        .font(.caption)
                    if !form.globalSkillSearchText.isEmpty {
                        Button {
                            form.globalSkillSearchText = ""
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 5)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))

                Toggle("仅看已选", isOn: $form.showOnlySelectedGlobalSkills)
                    .toggleStyle(.checkbox)
                    .font(.caption)

                Button("全选当前") {
                    form.selectGlobalSkills(filteredAvailableGlobalSkills.map(\.id))
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .mini))
                .disabled(filteredAvailableGlobalSkills.isEmpty)

                Button("清空") {
                    form.clearGlobalSkills()
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .mini))
                .disabled(form.selectedGlobalSkills.isEmpty)

                Button {
                    onRefreshGlobalSkills()
                } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(.caption)
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .mini))
                .help("重新扫描全局 Skills 目录")
            }

            if availableGlobalSkills.isEmpty {
                Text("尚未扫描到已安装的全局 Skills，请先在「全局设置 → 全局 Skills」中确认目录或点击同步。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 8)
            } else if filteredAvailableGlobalSkills.isEmpty {
                Text(form.showOnlySelectedGlobalSkills ? "尚未勾选任何全局 Skill。" : "未找到匹配的全局 Skill。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 8)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 4) {
                        ForEach(filteredAvailableGlobalSkills) { sk in
                            let isSelected = form.selectedGlobalSkills.contains(sk.id)
                            Button {
                                form.toggleGlobalSkill(sk.id)
                            } label: {
                                HStack(alignment: .top, spacing: 8) {
                                    Image(systemName: isSelected ? "checkmark.square.fill" : "square")
                                        .foregroundStyle(isSelected ? Color.accentColor : .secondary)
                                        .padding(.top, 2)
                                    VStack(alignment: .leading, spacing: 2) {
                                        HStack(spacing: 6) {
                                            Text(sk.name)
                                                .font(.caption.weight(.semibold))
                                                .foregroundStyle(.primary)
                                            if sk.name.lowercased() != sk.id.lowercased() {
                                                Text(sk.id)
                                                    .font(.system(.caption2, design: .monospaced))
                                                    .padding(.horizontal, 5)
                                                    .padding(.vertical, 1)
                                                    .background(Color.accentColor.opacity(0.10), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
                                                    .foregroundStyle(.secondary)
                                            }
                                            if sk.hasScripts {
                                                Text("scripts")
                                                    .font(.system(size: 10, design: .monospaced))
                                                    .foregroundStyle(.blue)
                                            }
                                            if sk.hasReferences {
                                                Text("refs")
                                                    .font(.system(size: 10, design: .monospaced))
                                                    .foregroundStyle(.purple)
                                            }
                                            Spacer()
                                        }
                                        if !sk.description.isEmpty {
                                            Text(sk.description)
                                                .font(.caption2)
                                                .foregroundStyle(.secondary)
                                                .lineLimit(2)
                                                .frame(maxWidth: .infinity, alignment: .leading)
                                        }
                                    }
                                }
                                .padding(.horizontal, 8)
                                .padding(.vertical, 6)
                                .background(
                                    isSelected ? Color.accentColor.opacity(0.08) : AppTheme.subtleFill.opacity(0.45),
                                    in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                                )
                                .overlay(
                                    RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                                        .strokeBorder(isSelected ? Color.accentColor.opacity(0.35) : Color.clear, lineWidth: 1)
                                )
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.vertical, 2)
                }
                .frame(minHeight: 150, maxHeight: 230)
            }
        }
    }

    // MARK: - Remote Agent Form

    private var remoteFormBody: some View {
        Form {
            if let onOpenCatalog {
                Section {
                    Button {
                        onOpenCatalog()
                    } label: {
                        HStack(spacing: 8) {
                            Image(systemName: "storefront.fill")
                                .foregroundStyle(.tint)
                            VStack(alignment: .leading, spacing: 1) {
                                Text("从远程目录一键导入")
                                    .font(.callout.weight(.semibold))
                                    .foregroundStyle(.primary)
                                Text("在 Agent 市场中浏览、探活并凭凭证接入远程 A2A Agent")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer(minLength: 6)
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.secondary)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("从远程目录一键导入 Agent")
                }
            }

            Section("远程 A2A 端点") {
                HStack {
                    TextField("远程 A2A Base URL（如 http://127.0.0.1:9000）", text: $form.endpointURL)
                    AsyncActionButton(
                        isLoading: form.isProbing,
                        loadingTitle: "探测中…",
                        spinnerTint: .accentColor,
                        isDisabled: form.endpointURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ) {
                        probeRemote()
                    } label: {
                        Text("探测 Card")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }

                SecureField("Authorization Header（可选，如 Bearer xxx）", text: $form.authHeader)

                if let probe = form.probeStatus {
                    Text(probe)
                        .font(.caption)
                        .foregroundStyle(probe.hasPrefix("成功") ? .green : .red)
                }
            }

            Section("基本信息") {
                TextField("名称（如：远程代码审计专家）", text: $form.name)
                TextField("简介", text: $form.description)
                avatarPickerGrid
            }
        }
        .formStyle(.grouped)
    }

    // MARK: - Visual Icon Picker Grid (Replaces raw SF Symbol names)

    private var avatarPickerGrid: some View {
        let selectedLabel = AppLabels.avatarOptions.first(where: { $0.symbol == form.avatar })?.label ?? "自定义图标"
        let columns = Array(repeating: GridItem(.flexible(), spacing: 6), count: 8)

        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("图标")
                Spacer()
                Text(selectedLabel)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            LazyVGrid(columns: columns, spacing: 6) {
                ForEach(AppLabels.avatarOptions) { opt in
                    let isSelected = form.avatar == opt.symbol
                    Button {
                        form.avatar = opt.symbol
                    } label: {
                        Image(systemName: opt.symbol)
                            .font(.body)
                            .foregroundStyle(isSelected ? Color.white : Color.primary)
                            .frame(maxWidth: .infinity)
                            .frame(height: 30)
                    }
                    .buttonStyle(
                        InteractiveCardButtonStyle(
                            tint: .accentColor,
                            cornerRadius: AppTheme.Radius.sm,
                            isSelected: isSelected,
                            baseFill: isSelected ? Color.accentColor : AppTheme.subtleFill,
                            hoverScale: 1.04
                        )
                    )
                    .accessibilityLabel("选择图标：\(opt.label)")
                    .help(opt.label)
                }
            }
        }
        .padding(.vertical, 2)
    }

    private func pickWorkingDirectory() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        if panel.runModal() == .OK, let url = panel.url {
            form.harnessWorkingDir = url.path
        }
    }

    private func testModelConnection() {
        form.isTestingConnection = true
        form.connectionResult = nil
        let provider = form.modelProvider
        let baseURL = form.modelBaseURL
        let apiKey = form.modelAPIKey
        let hasStored = form.hasExistingModelAPIKey && !form.clearModelAPIKey
        let model = form.modelName
        Task {
            let res = await LLMConnectionTester.test(
                provider: provider,
                baseURL: baseURL,
                apiKey: apiKey,
                hasStoredKey: hasStored,
                model: model
            )
            form.connectionResult = res
            form.isTestingConnection = false
        }
    }

    private func probeRemote() {
        form.isProbing = true
        form.probeStatus = nil
        let url = form.endpointURL.trimmingCharacters(in: .whitespacesAndNewlines)
        let auth = form.authHeader.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            do {
                let res = try await onDiscover(url, auth)
                if form.name.isEmpty { form.name = res.name }
                if form.description.isEmpty { form.description = res.description }
                form.endpointURL = res.endpointURL
                form.probeStatus = "成功探测：\(res.name)（流式: \(res.streaming ? "支持" : "不支持")）"
            } catch {
                form.probeStatus = "探测失败：\(error.localizedDescription)"
            }
            form.isProbing = false
        }
    }
}
