import SwiftUI

@MainActor
final class GroupFormState: ObservableObject {
    @Published var title: String
    @Published var groupMode: String
    @Published var moderatorAgentID: String
    @Published var maxRounds: Int
    @Published var autoGenerateConclusionCard: Bool
    @Published var selectedMemberIDs: Set<String>

    let editingID: String?

    init(group: ConversationModel?, allAgents: [AgentModel]) {
        self.editingID = group?.id
        self.title = group?.title ?? ""
        self.groupMode = group?.groupMode ?? "broadcast"
        self.moderatorAgentID = group?.moderatorAgentID ?? ""
        // Preserve existing max_rounds when editing an existing round-robin group (F8)
        self.maxRounds = group?.maxRounds ?? 1
        self.autoGenerateConclusionCard = group?.autoGenerateConclusionCard ?? false
        if let group {
            self.selectedMemberIDs = Set(group.memberAgentIDs)
        } else {
            self.selectedMemberIDs = Set(allAgents.map(\.id))
            if let orch = allAgents.first(where: \.isOrchestrator) {
                self.moderatorAgentID = orch.id
            }
        }
    }

    func toggle(_ id: String) {
        if selectedMemberIDs.contains(id) {
            selectedMemberIDs.remove(id)
        } else {
            selectedMemberIDs.insert(id)
        }
    }

    func selectAll(_ agents: [AgentModel]) {
        selectedMemberIDs = Set(agents.map(\.id))
    }

    func clearAll() {
        selectedMemberIDs.removeAll()
    }
}

struct GroupFormView: View {
    @StateObject private var form: GroupFormState
    let allAgents: [AgentModel]
    let isSaving: Bool
    let errorMessage: String?
    let onDismissError: () -> Void
    let onCancel: () -> Void
    let onSave: (String?, String, String, String?, Int, Bool, [String]) -> Void

    init(
        group: ConversationModel?,
        allAgents: [AgentModel],
        isSaving: Bool = false,
        errorMessage: String? = nil,
        onDismissError: @escaping () -> Void = {},
        onCancel: @escaping () -> Void,
        onSave: @escaping (String?, String, String, String?, Int, Bool, [String]) -> Void
    ) {
        _form = StateObject(wrappedValue: GroupFormState(group: group, allAgents: allAgents))
        self.allAgents = allAgents
        self.isSaving = isSaving
        self.errorMessage = errorMessage
        self.onDismissError = onDismissError
        self.onCancel = onCancel
        self.onSave = onSave
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(form.editingID == nil ? "创建智囊团群聊" : "编辑群聊设置")
                .font(.title2.bold())

            if let errorMessage {
                InlineErrorBanner(message: errorMessage, onDismiss: onDismissError)
            }

            Form {
                Section("群聊信息") {
                    TextField("群聊名称（如：架构评审委员会）", text: $form.title)

                    Picker("发言模式", selection: $form.groupMode) {
                        Text("广播并发（全员同时回复）").tag("broadcast")
                        Text("@点名模式（仅被 @ 的成员回复）").tag("mention")
                        Text("主持人模式（自动分诊挑选专家 + 总控汇总）").tag("moderator")
                        Text("轮流辩论（按序发言、互见观点）").tag("round_robin")
                    }

                    if form.groupMode == "moderator" {
                        Picker("指定总控 / 主持人", selection: $form.moderatorAgentID) {
                            Text("自动分诊（不指定固定总控）").tag("")
                            Divider()
                            ForEach(allAgents) { agent in
                                Text(agent.isOrchestrator ? "\(agent.name)（总控）" : agent.name)
                                    .tag(agent.id)
                            }
                        }
                        Text("指定总控后，系统将依据专家声明的 A2A Skills 分诊派单，并在专家完成后由总控输出最终汇总裁决。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if form.groupMode == "round_robin" {
                        Stepper("最大辩论轮次：\(form.maxRounds) 轮（上限 5 轮防死循环）", value: $form.maxRounds, in: 1...5)
                    }

                    Toggle("每轮结束后自动生成结论卡", isOn: $form.autoGenerateConclusionCard)
                    Text("开启后，每轮研讨正常结束且至少有 1 位专家有效发言时，将自动在后台汇总结构化结论卡（含引用溯源核验）；取消或无人回复的轮次不会触发。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                Section {
                    if allAgents.isEmpty {
                        Text("暂无可选 Agent，请先创建托管 Agent。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else {
                        ScrollView {
                            VStack(alignment: .leading, spacing: 8) {
                                ForEach(allAgents) { agent in
                                    let tint = AppTheme.agentTint(for: agent.id, isOrchestrator: agent.isOrchestrator)
                                    Toggle(isOn: Binding(
                                        get: { form.selectedMemberIDs.contains(agent.id) },
                                        set: { _ in form.toggle(agent.id) }
                                    )) {
                                        HStack(spacing: 8) {
                                            Image(systemName: agent.avatar.isEmpty ? "brain.head.profile" : agent.avatar)
                                                .foregroundStyle(tint)
                                            Text(agent.name)
                                                .font(.body)
                                            if agent.isOrchestrator {
                                                StatusPill(text: "总控", color: tint)
                                            }
                                            if !agent.description.isEmpty {
                                                Text("· \(agent.description)")
                                                    .font(.caption)
                                                    .foregroundStyle(.secondary)
                                                    .lineLimit(1)
                                            }
                                        }
                                    }
                                    .toggleStyle(.checkbox)
                                }
                            }
                            .padding(.vertical, 4)
                        }
                        .frame(maxHeight: 190)
                    }
                } header: {
                    HStack {
                        Text("选择群成员（已选 \(form.selectedMemberIDs.count)/\(allAgents.count) 位）")
                        Spacer()
                        if !allAgents.isEmpty {
                            Button("全选") { form.selectAll(allAgents) }
                                .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 6, verticalPadding: 2))
                                .font(.caption)
                            Button("清空") { form.clearAll() }
                                .buttonStyle(InteractiveGhostButtonStyle(tint: .secondary, horizontalPadding: 6, verticalPadding: 2))
                                .font(.caption)
                        }
                    }
                }
            }
            .formStyle(.grouped)

            HStack {
                Spacer()
                Button("取消", action: onCancel)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))
                    .keyboardShortcut(.cancelAction)
                    .disabled(isSaving)

                AsyncActionButton(
                    isLoading: isSaving,
                    loadingTitle: "保存中…",
                    spinnerTint: .white,
                    isDisabled: form.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                        form.selectedMemberIDs.isEmpty
                ) {
                    let orderedIDs = allAgents.map(\.id).filter { form.selectedMemberIDs.contains($0) }
                    let modID: String? = (form.groupMode == "moderator" && !form.moderatorAgentID.isEmpty) ? form.moderatorAgentID : nil
                    onSave(form.editingID, form.title, form.groupMode, modID, form.maxRounds, form.autoGenerateConclusionCard, orderedIDs)
                } label: {
                    Text("保存")
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 72))
            }
        }
        .padding(20)
        .frame(minWidth: 460, idealWidth: 520, maxWidth: 600, minHeight: 400, idealHeight: 480)
    }
}
