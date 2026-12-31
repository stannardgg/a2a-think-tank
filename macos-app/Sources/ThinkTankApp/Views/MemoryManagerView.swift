import SwiftUI

@MainActor
final class MemoryEditorState: ObservableObject {
    @Published var scope: String = "global"
    @Published var category: String = "preference"
    @Published var content: String = ""
    @Published var importance: Double = 0.8
    @Published var pendingDeleteMemory: MemoryModel?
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
                if vm.isLoadingMemories {
                    RotatingArcSpinner(size: 14, lineWidth: 1.8, tint: .accentColor)
                }
                Button("关闭") {
                    vm.showMemoryManager = false
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            // Filter & Search bar
            HStack(spacing: 10) {
                Picker("作用域", selection: $vm.memoryFilterScope) {
                    Text("全部").tag("")
                    Text("用户全局").tag("global")
                    Text("当前 Agent").tag("agent")
                    Text("群组共识").tag("group")
                }
                .labelsHidden()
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

                AsyncActionButton(
                    isLoading: vm.isLoadingMemories,
                    loadingTitle: "搜索中…",
                    spinnerTint: .accentColor
                ) {
                    Task { await vm.refreshMemories() }
                } label: {
                    Text("搜索")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            }

            // Memory list
            if vm.isLoadingMemories && vm.memories.isEmpty {
                VStack(spacing: 10) {
                    RotatingArcSpinner(size: 20, lineWidth: 2.2, tint: .accentColor)
                    Text("正在加载长期记忆…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, minHeight: 200)
            } else if vm.memories.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "tray")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("暂无长期记忆")
                        .font(.headline)
                        .foregroundStyle(.secondary)
                    Text("对话中提及个人偏好、项目背景或决策时会自动提炼，也可以在下方手动添加。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity, minHeight: 200)
            } else {
                List {
                    ForEach(vm.memories) { mem in
                        HStack(alignment: .top, spacing: 10) {
                            VStack(alignment: .leading, spacing: 5) {
                                HStack(spacing: 6) {
                                    StatusPill(text: AppLabels.memoryScopeLabel(mem.scope), color: .accentColor)
                                    StatusPill(text: AppLabels.memoryCategoryLabel(mem.category), color: .secondary)
                                    Text(String(format: "权重 %.1f", mem.importance))
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.secondary)
                                }
                                Text(mem.content)
                                    .font(.body)
                                    .textSelection(.enabled)
                            }
                            Spacer()
                            Button(role: .destructive) {
                                editor.pendingDeleteMemory = mem
                            } label: {
                                Image(systemName: "trash")
                                    .font(.caption)
                            }
                            .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, isDestructive: true))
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
                        .onSubmit { submitNewMemory() }

                    AsyncActionButton(
                        isLoading: vm.isSavingMemory,
                        loadingTitle: "添加中…",
                        spinnerTint: .white,
                        isDisabled: editor.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ) {
                        submitNewMemory()
                    } label: {
                        Text("添加")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, minWidth: 64))
                }
            }
        }
        .padding(20)
        .frame(minWidth: 540, idealWidth: 640, maxWidth: 760, minHeight: 420, idealHeight: 500, maxHeight: 640)
        .confirmationDialog(
            "确定删除这条长期记忆？",
            isPresented: Binding(
                get: { editor.pendingDeleteMemory != nil },
                set: { if !$0 { editor.pendingDeleteMemory = nil } }
            ),
            titleVisibility: .visible,
            presenting: editor.pendingDeleteMemory
        ) { mem in
            Button("确认删除", role: .destructive) {
                editor.pendingDeleteMemory = nil
                Task { await vm.deleteMemory(mem) }
            }
            Button("取消", role: .cancel) {
                editor.pendingDeleteMemory = nil
            }
        } message: { mem in
            Text(mem.content)
        }
    }

    private func submitNewMemory() {
        let text = editor.content.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !vm.isSavingMemory else { return }
        Task {
            let ok = await vm.addMemory(
                scope: editor.scope,
                category: editor.category,
                content: text,
                importance: editor.importance
            )
            if ok {
                editor.content = ""
            }
        }
    }
}
