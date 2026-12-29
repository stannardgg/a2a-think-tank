import SwiftUI

@MainActor
final class SettingsUIState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var isTestingConnection: Bool = false
    @Published var connectionResult: ConnectionTestResult?
    @Published var draftSummaryThreshold: Int = 32
    @Published var draftCharThreshold: Int = 48000
    @Published var draftKeepRecentWindow: Int = 12
    @Published var isSavingContextPolicy: Bool = false
}

struct SettingsView: View {
    @ObservedObject var vm: ThinkTankViewModel
    var isStandaloneWindow: Bool = false
    @StateObject private var ui = SettingsUIState()

    private var currentPreset: LLMProviderPreset? {
        LLMProviderPreset.find(vm.llmProvider)
    }

    private var providerSelection: Binding<String> {
        Binding(
            get: { vm.llmProvider },
            set: { newVal in
                guard vm.llmProvider != newVal else { return }
                vm.llmProvider = newVal
                ui.connectionResult = nil
                applyPreset(newVal)
            }
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text("全局设置")
                    .font(.title2.bold())
                Spacer()
                if !isStandaloneWindow {
                    Button("关闭") {
                        vm.showSettings = false
                        Task { await vm.loadSettings() }
                    }
                    .keyboardShortcut(.cancelAction)
                }
            }

            Picker("", selection: $ui.selectedTab) {
                Text("默认模型与 API").tag(0)
                Text("上下文窗口策略").tag(1)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            if ui.selectedTab == 0 {
                modelSettingsTab
            } else {
                contextPolicyTab
            }
        }
        .padding(20)
        .frame(minWidth: 480, idealWidth: 560, maxWidth: 640)
        .onAppear {
            syncContextDrafts()
        }
    }

    private var modelSettingsTab: some View {
        VStack(alignment: .leading, spacing: 14) {
            Form {
                Picker("模型供应商", selection: providerSelection) {
                    ForEach(LLMProviderPreset.all) { preset in
                        Text(preset.displayName).tag(preset.id)
                    }
                }

                if vm.llmProvider == "mock" {
                    Text("当前为本地离线 Mock 模式，无需配置 Base URL 与 API Key，适合功能与界面流程体验。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else {
                    TextField("Base URL", text: $vm.llmBaseURL)
                        .onChange(of: vm.llmBaseURL) { _, _ in ui.connectionResult = nil }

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
                    .onChange(of: vm.llmAPIKeyInput) { _, _ in ui.connectionResult = nil }

                    if let hint = currentPreset?.hint {
                        Text(hint)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .formStyle(.grouped)

            if let res = ui.connectionResult {
                HStack(spacing: 8) {
                    Image(systemName: res.success ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                        .foregroundStyle(res.success ? .green : .red)
                        .accessibilityHidden(true)
                    Text(res.message)
                        .font(.caption)
                        .foregroundStyle(res.success ? Color.primary : Color.red)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(
                    (res.success ? Color.green : Color.red).opacity(0.08),
                    in: RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                        .strokeBorder((res.success ? Color.green : Color.red).opacity(0.30), lineWidth: 1)
                )
            }

            Text("此配置用于未单独指定 API 的 Agent 以及后台摘要/记忆提炼；每个托管 Agent 也可在「编辑 Agent」中独立配置自己的模型与密钥。")
                .font(.caption)
                .foregroundStyle(.secondary)

            HStack(spacing: 10) {
                Button {
                    runConnectionTest()
                } label: {
                    if ui.isTestingConnection {
                        HStack(spacing: 5) {
                            ProgressView().controlSize(.mini)
                            Text("测试中…")
                        }
                    } else {
                        Label("测试连接", systemImage: "network")
                    }
                }
                .buttonStyle(.bordered)
                .disabled(ui.isTestingConnection || vm.isSavingSettings)

                Spacer()

                if !isStandaloneWindow {
                    Button("取消") {
                        vm.showSettings = false
                        Task { await vm.loadSettings() }
                    }
                    .disabled(vm.isSavingSettings)
                }

                Button {
                    Task {
                        await vm.saveSettings(closeSheet: !isStandaloneWindow)
                    }
                } label: {
                    if vm.isSavingSettings {
                        HStack(spacing: 5) {
                            ProgressView().controlSize(.mini)
                            Text("保存中…")
                        }
                    } else {
                        Text("保存配置")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(vm.isSavingSettings)
            }
        }
    }

    private var contextPolicyTab: some View {
        let presets: [(title: String, msg: Int, chars: Int, keep: Int)] = [
            ("紧凑", 16, 16000, 6),
            ("均衡", 32, 48000, 12),
            ("长窗口", 50, 100000, 18),
            ("超长", 80, 200000, 24)
        ]

        let clampedKeep = min(ui.draftKeepRecentWindow, max(2, ui.draftSummaryThreshold - 1))
        let hasChanges = ui.draftSummaryThreshold != vm.contextSummaryThreshold ||
            ui.draftCharThreshold != vm.contextCharThreshold ||
            clampedKeep != vm.contextKeepRecentWindow

        return VStack(alignment: .leading, spacing: 14) {
            Form {
                Section("快速预设") {
                    HStack(spacing: 8) {
                        ForEach(presets, id: \.title) { p in
                            let isSelected = ui.draftSummaryThreshold == p.msg &&
                                ui.draftCharThreshold == p.chars &&
                                ui.draftKeepRecentWindow == p.keep
                            Button {
                                ui.draftSummaryThreshold = p.msg
                                ui.draftCharThreshold = p.chars
                                ui.draftKeepRecentWindow = p.keep
                            } label: {
                                Text(p.title)
                                    .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.bordered)
                            .tint(isSelected ? .accentColor : .secondary)
                        }
                    }
                }

                Section("自动压缩阈值") {
                    Stepper(value: $ui.draftSummaryThreshold, in: 4...200, step: 4) {
                        HStack {
                            Text("自动压缩消息条数阈值")
                            Spacer()
                            Text("\(ui.draftSummaryThreshold) 条")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $ui.draftCharThreshold, in: 2000...250000, step: 4000) {
                        HStack {
                            Text("自动压缩字符预算上限")
                            Spacer()
                            Text("\(ui.draftCharThreshold) 字")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }

                    Stepper(value: $ui.draftKeepRecentWindow, in: 2...max(2, ui.draftSummaryThreshold - 1), step: 2) {
                        HStack {
                            Text("压缩后保留最近消息")
                            Spacer()
                            Text("\(clampedKeep) 条")
                                .font(.callout.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .formStyle(.grouped)

            Text("单聊或群聊的未压缩消息超过上述任一阈值时，系统会自动将较早的对话提炼为滚动摘要以节省 Token 并保持上下文连贯。")
                .font(.caption)
                .foregroundStyle(.secondary)

            HStack {
                Spacer()
                Button {
                    ui.draftKeepRecentWindow = clampedKeep
                    ui.isSavingContextPolicy = true
                    Task {
                        _ = await vm.saveContextPolicy(
                            summaryThreshold: ui.draftSummaryThreshold,
                            charThreshold: ui.draftCharThreshold,
                            keepRecentWindow: clampedKeep
                        )
                        ui.isSavingContextPolicy = false
                    }
                } label: {
                    if ui.isSavingContextPolicy {
                        HStack(spacing: 5) {
                            ProgressView().controlSize(.mini)
                            Text("应用中…")
                        }
                    } else {
                        Text("应用上下文策略")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(!hasChanges || ui.isSavingContextPolicy)
            }
        }
    }

    private func syncContextDrafts() {
        ui.draftSummaryThreshold = vm.contextSummaryThreshold
        ui.draftCharThreshold = vm.contextCharThreshold
        ui.draftKeepRecentWindow = vm.contextKeepRecentWindow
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

    private func runConnectionTest() {
        ui.isTestingConnection = true
        ui.connectionResult = nil
        let provider = vm.llmProvider
        let baseURL = vm.llmBaseURL
        let apiKey = vm.llmAPIKeyInput
        let hasStored = vm.hasAPIKey
        let model = vm.llmModel
        Task {
            let result = await LLMConnectionTester.test(
                provider: provider,
                baseURL: baseURL,
                apiKey: apiKey,
                hasStoredKey: hasStored,
                model: model
            )
            ui.connectionResult = result
            ui.isTestingConnection = false
        }
    }
}
