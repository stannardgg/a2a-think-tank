import SwiftUI

@MainActor
final class QASuiteUIState: ObservableObject {
    @Published var selectedTab: Int = 0
    @Published var includeOptional: Bool = true
    @Published var createGroup: Bool = true

    // Guardrail policy editor state
    @Published var stagedExecution: Bool = true
    @Published var isolateHeavySequential: Bool = true
    @Published var requireEvidenceChain: Bool = true
    @Published var tenantPoolText: String = ""

    @Published var enforceScope: Bool = true
    @Published var allowedDomainsText: String = ""
    @Published var allowedCIDRsText: String = ""
    @Published var scopeProbeInput: String = "http://127.0.0.1:8080/health"

    @Published var cbEnabled: Bool = true
    @Published var cbMax5xxRatePercent: Double = 20
    @Published var cbMinSamples: Int = 5
    @Published var cbMax5xxCount: Int = 5
    @Published var cbProbeIntervalSec: Int = 3
    @Published var cbProbeTimeoutSec: Int = 3
    @Published var cbProbePath: String = ""

    @Published var saveNotice: String?

    func load(from policy: QAGuardrailPolicyModel) {
        stagedExecution = policy.stagedExecution
        isolateHeavySequential = policy.isolateHeavySequential
        requireEvidenceChain = policy.requireEvidenceChain
        tenantPoolText = policy.tenantPool.joined(separator: ", ")

        enforceScope = policy.scope.enforceScope
        allowedDomainsText = policy.scope.allowedDomains.joined(separator: "\n")
        allowedCIDRsText = policy.scope.allowedCIDRs.joined(separator: "\n")

        cbEnabled = policy.circuitBreaker.enabled
        cbMax5xxRatePercent = max(1, min(100, (policy.circuitBreaker.max5xxRate * 100).rounded()))
        cbMinSamples = max(1, policy.circuitBreaker.minSamples)
        cbMax5xxCount = max(1, policy.circuitBreaker.max5xxCount)
        cbProbeIntervalSec = max(1, policy.circuitBreaker.probeIntervalSec)
        cbProbeTimeoutSec = max(1, policy.circuitBreaker.probeTimeoutSec)
        cbProbePath = policy.circuitBreaker.probePath
    }

    func buildPolicy() -> QAGuardrailPolicyModel {
        QAGuardrailPolicyModel(
            stagedExecution: stagedExecution,
            isolateHeavySequential: isolateHeavySequential,
            requireEvidenceChain: requireEvidenceChain,
            tenantPool: splitList(tenantPoolText),
            scope: ScopePolicyModel(
                enforceScope: enforceScope,
                allowedDomains: splitList(allowedDomainsText),
                allowedCIDRs: splitList(allowedCIDRsText)
            ),
            circuitBreaker: CircuitBreakerConfigModel(
                enabled: cbEnabled,
                max5xxRate: max(0.01, min(1.0, cbMax5xxRatePercent / 100.0)),
                minSamples: max(1, cbMinSamples),
                max5xxCount: max(1, cbMax5xxCount),
                probeIntervalSec: max(1, cbProbeIntervalSec),
                probeTimeoutSec: max(1, cbProbeTimeoutSec),
                probePath: cbProbePath.trimmingCharacters(in: .whitespacesAndNewlines)
            )
        )
    }

    private func splitList(_ raw: String) -> [String] {
        raw.components(separatedBy: CharacterSet(charactersIn: ",\n;"))
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
    }
}

struct QASuiteView: View {
    @ObservedObject var vm: ThinkTankViewModel
    @StateObject private var ui = QASuiteUIState()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .center, spacing: 12) {
                Image(systemName: "point.3.connected.trianglepath.dotted")
                    .font(.title2)
                    .foregroundStyle(.purple)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text("软件测试总控与治理中心")
                        .font(.title3.bold())
                    Text("管理 1+6 专家套件、执行隔离策略、证据链防幻觉门禁、Scope 白名单与 5xx 全局熔断")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("关闭") {
                    vm.showQASuiteManager = false
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
            }

            Picker("", selection: $ui.selectedTab) {
                Text("测试套件 (1+6)").tag(0)
                Text("隔离与安全护栏").tag(1)
                Text("运行审计与证据 (\(vm.qaRuns.count))").tag(2)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            Divider()

            if ui.selectedTab == 0 {
                presetsTab
            } else if ui.selectedTab == 1 {
                guardrailsTab
            } else {
                runsAuditTab
            }
        }
        .padding(20)
        .frame(minWidth: 640, idealWidth: 760, maxWidth: 880, minHeight: 460, idealHeight: 540, maxHeight: 700)
        .onAppear {
            ui.load(from: vm.qaGuardrails)
            Task {
                if vm.qaPresets.isEmpty {
                    await vm.refreshQAPresets()
                }
                await vm.loadQAGuardrails()
                ui.load(from: vm.qaGuardrails)
                await vm.refreshQARuns()
            }
        }
    }

    // MARK: - Tab 0: Built-in QA Presets (1 + 6)

    private var presetsTab: some View {
        VStack(alignment: .leading, spacing: 12) {
            if vm.qaPresets.isEmpty {
                VStack(spacing: 10) {
                    RotatingArcSpinner(size: 20, lineWidth: 2.2, tint: .purple)
                    Text("正在加载内置测试 Agent 套件目录…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 10) {
                        ForEach(vm.qaPresets) { preset in
                            presetRow(preset)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }

            Divider()

            HStack(spacing: 16) {
                Toggle("包含（可选）A2A 合规 Agent", isOn: $ui.includeOptional)
                Toggle("创建/保留「全栈软件测试智囊团」群聊", isOn: $ui.createGroup)
                Spacer()
                AsyncActionButton(
                    isLoading: vm.isProvisioningQASuite,
                    loadingTitle: "配置中…",
                    spinnerTint: .white
                ) {
                    Task {
                        let ok = await vm.ensureQASuite(includeOptional: ui.includeOptional, createGroup: ui.createGroup)
                        if ok {
                            vm.showQASuiteManager = false
                        }
                    }
                } label: {
                    Label("一键补齐全部测试 Agent", systemImage: "wand.and.stars")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
            }
        }
    }

    // MARK: - Tab 1: Guardrails (Isolation + Evidence Chain + Scope Whitelist + 5xx Circuit Breaker)

    private var guardrailsTab: some View {
        VStack(alignment: .leading, spacing: 12) {
            Form {
                Section("环境污染与执行隔离") {
                    Toggle("强制分阶段编排（Stage 1 变更分析 → Stage 2 只读/轻量并行 → Stage 3 破坏性/高负载隔离）", isOn: $ui.stagedExecution)
                    Toggle("Stage 3 破坏性扫描与压测专家严格串行隔离（防止并发压测与安全扫描互扰）", isOn: $ui.isolateHeavySequential)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("隔离租户池（逗号分隔，每位专家自动分配专属租户、账号、数据前缀与沙箱）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextField("qa-tenant-alpha, qa-tenant-beta, qa-tenant-gamma", text: $ui.tenantPoolText)
                            .font(.system(.body, design: .monospaced))
                    }
                }

                Section("抑制 AI 幻觉与误报（证据链门禁）") {
                    Toggle("启用确定性证据链强核验（无真实报文 / 轨迹 / 复现脚本 / 工具执行记录将自动降级为「疑似告警」）", isOn: $ui.requireEvidenceChain)
                    Text("遵循「LLM 负责探索与用例设计，确定性工具负责执行与断言」：仅附带通过核验的可复现证据才认定为「确认缺陷」。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                Section("安全边界：Scope 白名单") {
                    Toggle("强制启用 Scope 白名单（拦截未授权域名与 IP 段的扫描/请求）", isOn: $ui.enforceScope)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("允许域名 / 通配符（每行或逗号分隔，如 localhost、127.0.0.1、*.staging.local）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextEditor(text: $ui.allowedDomainsText)
                            .font(.system(size: 12, design: .monospaced))
                            .frame(height: 62)
                            .overlay(RoundedRectangle(cornerRadius: AppTheme.Radius.sm).strokeBorder(AppTheme.subtleBorder, lineWidth: 1))
                    }
                    VStack(alignment: .leading, spacing: 4) {
                        Text("允许 IP / CIDR 网段（每行或逗号分隔，如 127.0.0.0/8、10.0.0.0/8、192.168.0.0/16）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextEditor(text: $ui.allowedCIDRsText)
                            .font(.system(size: 12, design: .monospaced))
                            .frame(height: 62)
                            .overlay(RoundedRectangle(cornerRadius: AppTheme.Radius.sm).strokeBorder(AppTheme.subtleBorder, lineWidth: 1))
                    }

                    HStack(spacing: 8) {
                        TextField("输入目标 URL 测试当前已保存的白名单…", text: $ui.scopeProbeInput)
                            .font(.system(.caption, design: .monospaced))
                            .onSubmit {
                                Task { await vm.checkQAScope(url: ui.scopeProbeInput) }
                            }
                        AsyncActionButton(
                            isLoading: vm.isCheckingQAScope,
                            loadingTitle: "校验中…",
                            spinnerTint: .accentColor
                        ) {
                            Task { await vm.checkQAScope(url: ui.scopeProbeInput) }
                        } label: {
                            Text("校验 URL")
                        }
                        .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                    }
                    if let res = vm.scopeCheckResult {
                        HStack(spacing: 6) {
                            Image(systemName: res.allowed ? "checkmark.shield.fill" : "shield.slash.fill")
                                .foregroundStyle(res.allowed ? .green : .red)
                            Text(res.reason)
                                .font(.caption)
                                .foregroundStyle(res.allowed ? .green : .red)
                        }
                    }
                }

                Section("防失控：全局 5xx 熔断器（自动广播 A2A Task Cancel）") {
                    Toggle("启用实时 5xx 健康监测与自动熔断", isOn: $ui.cbEnabled)
                    HStack {
                        Text("5xx 错误率熔断阈值：\(Int(ui.cbMax5xxRatePercent))%")
                        Slider(value: $ui.cbMax5xxRatePercent, in: 1...80, step: 1)
                    }
                    Stepper("比例熔断最小样本数：\(ui.cbMinSamples) 次", value: $ui.cbMinSamples, in: 1...50)
                    Stepper("5xx 次数硬上限（达到立即熔断）：\(ui.cbMax5xxCount) 次", value: $ui.cbMax5xxCount, in: 1...50)
                    Stepper("主动健康探测间隔：\(ui.cbProbeIntervalSec) 秒", value: $ui.cbProbeIntervalSec, in: 1...60)
                    Stepper("单次探测超时：\(ui.cbProbeTimeoutSec) 秒", value: $ui.cbProbeTimeoutSec, in: 1...30)
                    TextField("可选健康探测相对路径（如 /health，留空则探测目标根路径）", text: $ui.cbProbePath)
                        .font(.system(.caption, design: .monospaced))
                }
            }
            .formStyle(.grouped)

            HStack {
                if let notice = ui.saveNotice {
                    Label(notice, systemImage: "checkmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(.green)
                }
                Spacer()
                Button("恢复默认安全策略") {
                    ui.load(from: .defaultPolicy)
                    ui.saveNotice = nil
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary))

                AsyncActionButton(
                    isLoading: vm.isSavingGuardrails,
                    loadingTitle: "保存中…",
                    spinnerTint: .white
                ) {
                    Task {
                        let ok = await vm.saveQAGuardrails(ui.buildPolicy())
                        if ok {
                            ui.load(from: vm.qaGuardrails)
                            ui.saveNotice = "已保存并立即生效"
                        }
                    }
                } label: {
                    Label("保存治理策略", systemImage: "checkmark.shield.fill")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .primary))
            }
        }
    }

    // MARK: - Tab 2: Run Audit & Evidence Inspector

    private var runsAuditTab: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("展示每次分阶段编排的隔离租户/沙箱映射、证据链核验明细与 5xx 熔断遥测")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer()
                AsyncActionButton(
                    isLoading: vm.isLoadingQARuns,
                    loadingTitle: "刷新中…",
                    spinnerTint: .accentColor
                ) {
                    Task { await vm.refreshQARuns() }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
            }

            if vm.isLoadingQARuns && vm.qaRuns.isEmpty {
                VStack(spacing: 10) {
                    RotatingArcSpinner(size: 20, lineWidth: 2.2, tint: .accentColor)
                    Text("正在加载运行审计记录…")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if vm.qaRuns.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "shield.lefthalf.filled")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("暂无分阶段治理测试记录")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Text("在「测试总控 Agent」中发起测试任务并启动分阶段编排后，隔离上下文、证据链与 5xx 遥测将实时记录于此。")
                        .font(.caption)
                        .foregroundStyle(.tertiary)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: 460)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        ForEach(vm.qaRuns) { run in
                            runAuditCard(run)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    private func runAuditCard(_ run: QARunRecordModel) -> some View {
        let statusColor = AppLabels.qaRunStatusColor(run.status)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                StatusPill(text: AppLabels.qaRunStatusLabel(run.status), color: statusColor)

                Text(run.id)
                    .font(.system(.caption, design: .monospaced).bold())

                if !run.targetURL.isEmpty {
                    Text(MessageRenderCache.shared.linkifiedPlainText(for: run.targetURL, workingDir: nil))
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Spacer()

                if run.status == "running" {
                    AsyncActionButton(
                        isLoading: vm.abortingQARunIDs.contains(run.id),
                        loadingTitle: "熔断中…",
                        spinnerTint: .white
                    ) {
                        Task { await vm.abortQARun(id: run.id) }
                    } label: {
                        Label("紧急熔断", systemImage: "bolt.slash.fill")
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .destructive, controlSize: .small))
                }
            }

            if !run.summary.isEmpty {
                Text(MessageRenderCache.shared.linkifiedPlainText(for: run.summary, workingDir: nil))
                    .font(.caption)
                    .foregroundStyle(.primary)
            }

            HStack(spacing: 14) {
                Label("确认缺陷: \(run.confirmedDefects)", systemImage: "checkmark.shield.fill")
                    .foregroundStyle(run.confirmedDefects > 0 ? .red : .secondary)
                Label("疑似告警: \(run.suspectedAlerts)", systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(run.suspectedAlerts > 0 ? .orange : .secondary)
                Label(
                    "5xx 遥测: \(run.circuitBreaker.observed5xx)/\(run.circuitBreaker.observedTotal) (\(String(format: "%.1f%%", run.circuitBreaker.observed5xxRate * 100)))",
                    systemImage: "waveform.path.ecg"
                )
                .foregroundStyle(run.circuitBreaker.tripped ? .red : .secondary)
                if run.circuitBreaker.canceledTasksCount > 0 {
                    Label("已取消任务: \(run.circuitBreaker.canceledTasksCount)", systemImage: "stop.circle.fill")
                        .foregroundStyle(.red)
                }
            }
            .font(.caption)

            if !run.stages.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(run.stages) { stage in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                Text("阶段 \(stage.stageIndex)")
                                    .font(.caption.bold())
                                    .foregroundStyle(.purple)
                                Text(stage.name)
                                    .font(.caption.weight(.semibold))
                                StatusPill(text: stage.mode == "sequential" ? "串行隔离" : "并行隔离", color: .indigo)
                                Spacer()
                                Text(AppLabels.qaStageStatusLabel(stage.status))
                                    .font(.caption)
                                    .foregroundStyle(AppLabels.qaTaskStatusColor(stage.status))
                            }
                            ForEach(stage.tasks) { t in
                                HStack(spacing: 8) {
                                    Text("• \(t.agentName)")
                                        .font(.caption.weight(.medium))
                                    if let tc = t.testContext {
                                        Text("租户: \(tc.tenantID)")
                                            .font(.system(.caption, design: .monospaced))
                                            .foregroundStyle(.teal)
                                        Text("前缀: \(tc.dataPrefix)")
                                            .font(.system(.caption, design: .monospaced))
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    Text("确认 \(t.confirmedCount) / 疑似 \(t.suspectedCount)")
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.secondary)
                                    Text(AppLabels.qaTaskStatusLabel(t.status))
                                        .font(.caption.weight(.medium))
                                        .foregroundStyle(AppLabels.qaTaskStatusColor(t.status))
                                }
                                .padding(.leading, 8)
                            }
                        }
                        .padding(8)
                        .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.md))
                    }
                }
            }

            if !run.findings.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text("证据链核验明细 (\(run.findings.count))")
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    ForEach(run.findings) { f in
                        QAFindingCardView(finding: f)
                    }
                }
            }
        }
        .padding(12)
        .background(statusColor.opacity(0.05), in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(statusColor.opacity(0.32), lineWidth: 1)
        )
    }

    private func presetRow(_ preset: QAPresetItem) -> some View {
        let installedAgent = vm.agents.first {
            (!$0.presetKey.isEmpty && $0.presetKey == preset.presetKey) ||
            $0.name.caseInsensitiveCompare(preset.name) == .orderedSame
        }
        let isOrchestrator = preset.role == "orchestrator"
        let tint = AppTheme.agentTint(for: preset.presetKey, isOrchestrator: isOrchestrator)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 10) {
                Image(systemName: preset.avatar)
                    .font(.title3)
                    .foregroundStyle(tint)
                    .frame(width: 30, height: 30)
                    .background(tint.opacity(0.14), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(preset.name)
                            .font(.subheadline.weight(.semibold))
                        if isOrchestrator {
                            StatusPill(text: "总控", color: tint)
                        }
                        if preset.optional {
                            StatusPill(text: "可选", color: .orange)
                        }
                        if installedAgent != nil {
                            Label("已就绪", systemImage: "checkmark.circle.fill")
                                .font(.caption)
                                .foregroundStyle(.green)
                        }
                    }
                    Text("关注角度：\(preset.focus)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                Spacer()

                if let existing = installedAgent {
                    Button("打开对话") {
                        vm.showQASuiteManager = false
                        Task { await vm.applySelection(.agent(existing.id)) }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                } else {
                    Button("添加") {
                        Task {
                            _ = await vm.ensureQASuite(
                                includeOptional: true,
                                createGroup: false,
                                presetKeys: [preset.presetKey]
                            )
                        }
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
                    .disabled(vm.isProvisioningQASuite)
                }
            }

            HStack(alignment: .top, spacing: 16) {
                VStack(alignment: .leading, spacing: 3) {
                    Text("声明技能")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    HStack(spacing: 4) {
                        ForEach(preset.skills) { sk in
                            Text(sk.name.isEmpty ? sk.id : sk.name)
                                .font(.caption)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(Color.indigo.opacity(0.11), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xs))
                                .foregroundStyle(.indigo)
                        }
                    }
                }

                VStack(alignment: .leading, spacing: 3) {
                    Text("底层工具建议")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(preset.recommendedTools.joined(separator: "、"))
                        .font(.caption)
                        .foregroundStyle(.primary)
                }

                Spacer(minLength: 8)

                VStack(alignment: .leading, spacing: 3) {
                    Text("产出证据")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(preset.outputArtifacts.joined(separator: "、"))
                        .font(.caption)
                        .foregroundStyle(.primary)
                }
            }
        }
        .padding(12)
        .background(isOrchestrator ? tint.opacity(0.06) : AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                .strokeBorder(isOrchestrator ? tint.opacity(0.32) : AppTheme.subtleBorder, lineWidth: 1)
        )
    }
}
