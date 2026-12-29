import SwiftUI

@MainActor
final class MemoryEditorState: ObservableObject {
    @Published var scope: String = "global"
    @Published var category: String = "preference"
    @Published var content: String = ""
    @Published var importance: Double = 0.8
}

struct MemoryManagerView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var editor = MemoryEditorState()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Label("长期记忆管理", systemImage: "brain")
                    .font(.title2.bold())
                Spacer()
                Button("关闭") {
                    vm.showMemoryManager = false
                }
            }

            // Filter & Search bar
            HStack(spacing: 10) {
                Picker("作用域", selection: $vm.memoryFilterScope) {
                    Text("全部").tag("")
                    Text("用户全局").tag("global")
                    Text("当前 Agent 专属").tag("agent")
                    Text("群组共识").tag("group")
                }
                .pickerStyle(.segmented)
                .frame(maxWidth: 320)
                .onChange(of: vm.memoryFilterScope) { _, _ in
                    Task { await vm.refreshMemories() }
                }

                TextField("搜索记忆关键词…", text: $vm.memorySearchQuery)
                    .textFieldStyle(.roundedBorder)
                    .onSubmit {
                        Task { await vm.refreshMemories() }
                    }

                Button("搜索") {
                    Task { await vm.refreshMemories() }
                }
            }

            // Memory list
            if vm.memories.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "tray")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("暂无长期记忆")
                        .foregroundStyle(.secondary)
                    Text("对话中提及个人偏好、项目背景或决策时会自动提炼，也可以在下方手动添加。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, minHeight: 180)
            } else {
                List {
                    ForEach(vm.memories) { mem in
                        HStack(alignment: .top, spacing: 10) {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack(spacing: 6) {
                                    Text(scopeLabel(mem.scope))
                                        .font(.caption2.bold())
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(Color.accentColor.opacity(0.15))
                                        .clipShape(Capsule())
                                    Text(mem.category)
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                    Text(String(format: "权重 %.1f", mem.importance))
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                                Text(mem.content)
                                    .font(.body)
                                    .textSelection(.enabled)
                            }
                            Spacer()
                            Button(role: .destructive) {
                                Task { await vm.deleteMemory(mem) }
                            } label: {
                                Image(systemName: "trash")
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("删除记忆")
                            .help("删除该条长期记忆")
                        }
                        .padding(.vertical, 4)
                    }
                }
                .listStyle(.bordered)
                .frame(minHeight: 200)
            }

            Divider()

            // Quick add form
            VStack(alignment: .leading, spacing: 8) {
                Text("手动添加一条长期记忆")
                    .font(.subheadline.bold())

                HStack(spacing: 10) {
                    Picker("范围", selection: $editor.scope) {
                        Text("用户全局").tag("global")
                        if vm.selectedAgent != nil {
                            Text("仅当前 Agent").tag("agent")
                        }
                    }
                    .frame(width: 170)

                    Picker("分类", selection: $editor.category) {
                        Text("偏好").tag("preference")
                        Text("事实").tag("fact")
                        Text("决策").tag("decision")
                        Text("经验").tag("experience")
                    }
                    .frame(width: 140)

                    Spacer()
                }

                HStack(spacing: 10) {
                    TextField("例如：我的后端技术栈偏好 Go + SQLite，回复尽量简洁", text: $editor.content)
                        .textFieldStyle(.roundedBorder)

                    Button("添加") {
                        let text = editor.content.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !text.isEmpty else { return }
                        editor.content = ""
                        Task {
                            await vm.addMemory(
                                scope: editor.scope,
                                category: editor.category,
                                content: text,
                                importance: editor.importance
                            )
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(editor.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        .padding(20)
        .frame(minWidth: 520, idealWidth: 620, maxWidth: 740, minHeight: 400, idealHeight: 480, maxHeight: 620)
    }

    private func scopeLabel(_ scope: String) -> String {
        switch scope {
        case "global": return "全局"
        case "agent": return "Agent 专属"
        case "group": return "群组"
        default: return scope
        }
    }
}
