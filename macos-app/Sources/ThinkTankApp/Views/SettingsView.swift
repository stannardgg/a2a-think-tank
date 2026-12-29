import SwiftUI

struct SettingsView: View {
    @ObservedObject var vm: ThinkTankViewModel

    private var currentPreset: LLMProviderPreset? {
        LLMProviderPreset.find(vm.llmProvider)
    }

    private var providerSelection: Binding<String> {
        Binding(
            get: { vm.llmProvider },
            set: { newVal in
                guard vm.llmProvider != newVal else { return }
                vm.llmProvider = newVal
                applyPreset(newVal)
            }
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("全局默认模型与 API 设置")
                .font(.title2.bold())

            Form {
                Picker("模型供应商", selection: providerSelection) {
                    ForEach(LLMProviderPreset.all) { preset in
                        Text(preset.displayName).tag(preset.id)
                    }
                }

                if vm.llmProvider == "mock" {
                    Text("当前为本地离线 Mock 模式，无需配置 Base URL 与 API Key。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else {
                    TextField("Base URL", text: $vm.llmBaseURL)
                    TextField("默认模型名称", text: $vm.llmModel)

                    if let models = currentPreset?.suggestedModels, !models.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                Text("常用模型:")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                ForEach(models, id: \.self) { model in
                                    Button(model) {
                                        vm.llmModel = model
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(.small)
                                }
                            }
                        }
                    }

                    SecureField(
                        vm.hasAPIKey ? "已配置 API Key（留空保持不变）" : "请输入 API Key",
                        text: $vm.llmAPIKeyInput
                    )

                    if let hint = currentPreset?.hint {
                        Text(hint)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }

            Text("提示：此处为全局默认配置（用于未单独配置 API 的 Agent 以及后台摘要/记忆提取）；每个托管 Agent 均可在「编辑 Agent」中完全独立配置自己的模型、Base URL 与 API Key。")
                .font(.caption)
                .foregroundStyle(.secondary)

            HStack {
                Spacer()
                Button("取消") {
                    vm.showSettings = false
                    Task { await vm.loadSettings() }
                }
                .keyboardShortcut(.cancelAction)

                Button("保存") {
                    Task { await vm.saveSettings() }
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent)
            }
        }
        .padding(20)
        .frame(minWidth: 440, idealWidth: 540, maxWidth: 600)
    }

    private func applyPreset(_ provider: String) {
        if provider == "mock" {
            vm.llmBaseURL = ""
            vm.llmModel = ""
            return
        }
        guard let preset = LLMProviderPreset.find(provider),
              !preset.defaultBaseURL.isEmpty else {
            return
        }
        vm.llmBaseURL = preset.defaultBaseURL
        vm.llmModel = preset.defaultModel
    }
}
