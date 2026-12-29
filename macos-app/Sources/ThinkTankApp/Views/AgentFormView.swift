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
    let endpointURL: String
    let authHeader: String
    let inputModes: [String]
}

@MainActor
final class AgentFormState: ObservableObject {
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

    @Published var isProbing: Bool = false
    @Published var probeStatus: String?

    let editingID: String?
    let hasExistingModelAPIKey: Bool

    static let avatarOptions = [
        "brain.head.profile",
        "point.3.connected.trianglepath.dotted",
        "checkmark.seal.fill",
        "macwindow",
        "shield.lefthalf.filled",
        "speedometer",
        "arrow.triangle.branch",
        "antenna.radiowaves.left.and.right",
        "laptopcomputer",
        "terminal.fill",
        "cpu",
        "briefcase.fill",
        "hammer.fill",
        "scale.3d",
        "chart.line.uptrend.xyaxis",
        "globe.asia.australia.fill"
    ]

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
            endpointURL: endpointURL,
            authHeader: authHeader,
            inputModes: builtInputModes
        )
    }
}

struct AgentFormView: View {
    @StateObject private var form: AgentFormState
    let onDiscover: (String, String) async throws -> DiscoverAgentResponse
    let onCancel: () -> Void
    let onSave: (AgentFormSubmission) -> Void

    init(
        agent: AgentModel?,
        onDiscover: @escaping (String, String) async throws -> DiscoverAgentResponse,
        onCancel: @escaping () -> Void,
        onSave: @escaping (AgentFormSubmission) -> Void
    ) {
        _form = StateObject(wrappedValue: AgentFormState(agent: agent))
        self.onDiscover = onDiscover
        self.onCancel = onCancel
        self.onSave = onSave
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(form.editingID == nil ? "新增 Agent" : "编辑 Agent")
                .font(.title2.bold())

            if form.editingID == nil {
                Picker("Agent 类型", selection: $form.agentType) {
                    Text("平台托管 Agent").tag("hosted")
                    Text("外部远程 A2A Agent").tag("remote")
                }
                .pickerStyle(.segmented)
            }

            Form {
                if form.agentType == "remote" {
                    Section("远程 A2A 端点") {
                        HStack {
                            TextField("远程 A2A Base URL（如 http://127.0.0.1:9000）", text: $form.endpointURL)
                            Button(form.isProbing ? "探测中…" : "探测 Card") {
                                probeRemote()
                            }
                            .disabled(form.isProbing || form.endpointURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }

                        SecureField("Authorization Header（可选，如 Bearer xxx）", text: $form.authHeader)

                        if let probe = form.probeStatus {
                            Text(probe)
                                .font(.caption)
                                .foregroundStyle(probe.hasPrefix("成功") ? .green : .red)
                        }
                    }
                }

                Section("基本信息") {
                    TextField("名称（如：系统架构师）", text: $form.name)

                    if form.agentType == "hosted" {
                        Picker("角色定位", selection: $form.role) {
                            Text("专家 Agent").tag("specialist")
                            Text("总控编排 Agent").tag("orchestrator")
                        }
                    }

                    Picker("图标", selection: $form.avatar) {
                        ForEach(AgentFormState.avatarOptions, id: \.self) { sym in
                            Label(sym, systemImage: sym).tag(sym)
                        }
                    }

                    TextField("简介", text: $form.description)
                }

                if form.agentType == "hosted" {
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
                            Text("将使用右上角「全局设置」中的 API Base URL 与 API Key。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        } else if form.modelProvider == "mock" {
                            Text("此 Agent 将独立使用本地 Mock 响应，无需配置 API Key。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        } else {
                            let preset = LLMProviderPreset.find(form.modelProvider)
                            TextField("API Base URL", text: $form.modelBaseURL)
                            TextField("模型名称（如 gemini-4-hydrogen / deepseek-chat / gpt-4o）", text: $form.modelName)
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
                                            .buttonStyle(.bordered)
                                            .controlSize(.small)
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
                            if let hint = preset?.hint {
                                Text(hint)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            if form.hasExistingModelAPIKey && form.modelAPIKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                Toggle("清除已保存的专属 API Key", isOn: $form.clearModelAPIKey)
                                    .font(.caption)
                            }
                        }
                    }

                    Section("本机操作与 A2A 编排（Agent Harness）") {
                        Toggle("启用 Harness（允许该 Agent 调用工具操作 MacBook 或调度 A2A 专家）", isOn: $form.harnessEnabled)

                        if form.harnessEnabled {
                            Picker("安全确认策略", selection: $form.harnessApprovalPolicy) {
                                Text("分级确认（只读/截屏/A2A 派单自动，写入/命令/GUI 需确认）").tag("ask_writes")
                                Text("严格逐次确认（所有工具调用均需确认）").tag("always_ask")
                                Text("全自动执行（内置高危命令拦截 + 随时可停止）").tag("auto")
                            }

                            VStack(alignment: .leading, spacing: 6) {
                                Text("允许使用的工具能力")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                Toggle("A2A 多 Agent 编排与协议校验（list / card / delegate / staged plan / conformance）", isOn: $form.toolGroupA2A)
                                Toggle("QA 证据链缺陷上报（report_qa_finding 确定性核验）", isOn: $form.toolGroupQA)
                                Toggle("终端 Shell 命令（run_shell）", isOn: $form.toolGroupShell)
                                Toggle("本地文件读写与搜索（read / write / edit / list / search）", isOn: $form.toolGroupFilesystem)
                                Toggle("macOS 应用与 AppleScript 控制（open / osascript / 剪贴板 / 通知）", isOn: $form.toolGroupMacOS)
                                Toggle("屏幕截图与键鼠 GUI 控制（截屏 / 窗口 / 点击 / 输入 / 快捷键）", isOn: $form.toolGroupGUI)
                            }

                            HStack {
                                TextField("默认工作目录（留空则为用户主目录 ~）", text: $form.harnessWorkingDir)
                                Button("选择目录…") {
                                    pickWorkingDirectory()
                                }
                            }

                            Stepper("单轮最大执行步数: \(form.harnessMaxSteps) 步", value: $form.harnessMaxSteps, in: 1...40)
                            Stepper("单次命令超时: \(form.harnessCommandTimeoutSec) 秒", value: $form.harnessCommandTimeoutSec, in: 10...300, step: 10)
                        }
                    }

                    Section("A2A 声明技能（Skills，写入 Agent Card）") {
                        if !form.skills.isEmpty {
                            VStack(alignment: .leading, spacing: 6) {
                                ForEach(form.skills) { sk in
                                    HStack(alignment: .top, spacing: 8) {
                                        Text(sk.id)
                                            .font(.system(.caption, design: .monospaced))
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(Color.accentColor.opacity(0.14))
                                            .clipShape(RoundedRectangle(cornerRadius: 4))
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(sk.name)
                                                .font(.caption.weight(.semibold))
                                            if !sk.description.isEmpty {
                                                Text(sk.description)
                                                    .font(.caption2)
                                                    .foregroundStyle(.secondary)
                                            }
                                        }
                                        Spacer()
                                        Button(role: .destructive) {
                                            form.removeSkill(sk.id)
                                        } label: {
                                            Image(systemName: "trash")
                                                .font(.caption)
                                        }
                                        .buttonStyle(.plain)
                                        .accessibilityLabel("删除技能 \(sk.name)")
                                        .help("删除该技能")
                                    }
                                }
                            }
                        }

                        HStack(spacing: 6) {
                            TextField("Skill ID（如 api_contract_test）", text: $form.newSkillID)
                            TextField("中文名", text: $form.newSkillName)
                                .frame(width: 120)
                            Button("添加") {
                                form.addSkill()
                            }
                            .disabled(form.newSkillID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
                                      form.newSkillName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }
                        TextField("Skill 描述（可选）", text: $form.newSkillDescription)
                    }

                    Section("多模态能力（写入 A2A Agent Card）") {
                        Toggle("支持图片输入 (image/*)", isOn: $form.supportsImages)
                        Toggle("支持文档与代码附件 (text/*, PDF, JSON)", isOn: $form.supportsDocuments)
                    }

                    Section("System Prompt（人设与指令）") {
                        TextEditor(text: $form.systemPrompt)
                            .font(.body)
                            .frame(minHeight: 100)
                    }
                }
            }
            .formStyle(.grouped)

            HStack {
                Spacer()
                Button("取消", action: onCancel)
                    .keyboardShortcut(.cancelAction)
                Button("保存") {
                    onSave(form.buildSubmission())
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent)
                .disabled(
                    form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                    (form.agentType == "remote" && form.endpointURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                )
            }
        }
        .padding(20)
        .frame(minWidth: 480, idealWidth: 560, maxWidth: 640, minHeight: 420, idealHeight: 500, maxHeight: 680)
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
