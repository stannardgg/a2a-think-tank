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
            }

            Picker("", selection: $ui.selectedTab) {
                Text("测试套件 (1+6)").tag(0)
                Text("隔离与安全护栏").tag(1)
                Text("运行审计与证据 (\(vm.qaRuns.count))").tag(2)
            }
            .pickerStyle(.segmented)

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
        .frame(minWidth: 620, idealWidth: 740, maxWidth: 860, minHeight: 440, idealHeight: 500, maxHeight: 680)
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
                VStack(spacing: 8) {
                    ProgressView()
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
                Button {
                    Task {
                        await vm.ensureQASuite(includeOptional: ui.includeOptional, createGroup: ui.createGroup)
                        vm.showQASuiteManager = false
                    }
                } label: {
                    if vm.isProvisioningQASuite {
                        ProgressView().controlSize(.small)
                    } else {
                        Label("一键补齐全部测试 Agent", systemImage: "wand.and.stars")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(vm.isProvisioningQASuite)
            }
        }
    }

    // MARK: - Tab 1: Guardrails (Isolation + Evidence Chain + Scope Whitelist + 5xx Circuit Breaker)

    private var guardrailsTab: some View {
        VStack(alignment: .leading, spacing: 12) {
            Form {
                Section("1. 环境污染与执行隔离") {
                    Toggle("强制分阶段编排（Stage 1 变更分析 → Stage 2 只读/轻量并行 → Stage 3 破坏性/高负载隔离）", isOn: $ui.stagedExecution)
                    Toggle("Stage 3 破坏性扫描与压测专家严格串行隔离（防止并发压测与安全扫描互扰）", isOn: $ui.isolateHeavySequential)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("隔离租户池（逗号分隔，每位专家自动分配专属 Tenant / Account / DataPrefix / Sandbox）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextField("qa-tenant-alpha, qa-tenant-beta, qa-tenant-gamma", text: $ui.tenantPoolText)
                            .font(.system(.body, design: .monospaced))
                    }
                }

                Section("2. 抑制 AI 幻觉与误报（证据链门禁）") {
                    Toggle("启用确定性证据链强核验（无真实 HTTP 报文 / Playwright Trace / 复现脚本 / 工具执行 ID 将自动降级为「疑似告警」）", isOn: $ui.requireEvidenceChain)
                    Text("遵循「LLM 负责探索与用例设计，确定性工具负责执行与断言」：仅附带通过核验的可复现 Artifact 才认定为「确认缺陷」。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                Section("3. 安全边界：Scope 白名单") {
                    Toggle("强制启用 Scope 白名单（拦截任何未授权域名与 IP 段的扫描/请求）", isOn: $ui.enforceScope)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("允许域名 / 通配符（每行或逗号分隔，如 localhost、127.0.0.1、*.staging.local）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextEditor(text: $ui.allowedDomainsText)
                            .font(.system(.caption, design: .monospaced))
                            .frame(height: 62)
                            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color.secondary.opacity(0.25), lineWidth: 1))
                    }
                    VStack(alignment: .leading, spacing: 4) {
                        Text("允许 IP / CIDR 网段（每行或逗号分隔，如 127.0.0.0/8、10.0.0.0/8、192.168.0.0/16）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        TextEditor(text: $ui.allowedCIDRsText)
                            .font(.system(.caption, design: .monospaced))
                            .frame(height: 62)
                            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color.secondary.opacity(0.25), lineWidth: 1))
                    }

                    HStack(spacing: 8) {
                        TextField("输入目标 URL 测试当前已保存的白名单…", text: $ui.scopeProbeInput)
                            .font(.system(.caption, design: .monospaced))
                        Button("校验 URL") {
                            Task { await vm.checkQAScope(url: ui.scopeProbeInput) }
                        }
                        .controlSize(.small)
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

                Section("4. 防失控：全局 5xx 熔断器（自动广播 A2A Task Cancel）") {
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
                Button {
                    Task {
                        let ok = await vm.saveQAGuardrails(ui.buildPolicy())
                        if ok {
                            ui.load(from: vm.qaGuardrails)
                            ui.saveNotice = "已保存并立即生效"
                        }
                    }
                } label: {
                    if vm.isSavingGuardrails {
                        ProgressView().controlSize(.small)
                    } else {
                        Label("保存治理策略", systemImage: "checkmark.shield.fill")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(vm.isSavingGuardrails)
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
                Button {
                    Task { await vm.refreshQARuns() }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
                .controlSize(.small)
            }

            if vm.isLoadingQARuns && vm.qaRuns.isEmpty {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if vm.qaRuns.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "shield.lefthalf.filled")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("暂无分阶段治理测试记录")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Text("在「测试总控 Agent」中发起测试任务并调用 run_staged_qa_plan 后，隔离上下文、证据链与 5xx 遥测将实时记录于此。")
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
        let statusColor = runStatusColor(run.status)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(runStatusLabel(run.status))
                    .font(.caption2.bold())
                    .padding(.horizontal, 7)
                    .padding(.vertical, 2)
                    .background(statusColor.opacity(0.16))
                    .foregroundStyle(statusColor)
                    .clipShape(Capsule())

                Text(run.id)
                    .font(.system(.caption, design: .monospaced).bold())

                if !run.targetURL.isEmpty {
                    Text(run.targetURL)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Spacer()

                if run.status == "running" {
                    Button(role: .destructive) {
                        Task { await vm.abortQARun(id: run.id) }
                    } label: {
                        Label("紧急熔断", systemImage: "bolt.slash.fill")
                            .font(.caption2)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.red)
                    .controlSize(.small)
                }
            }

            if !run.summary.isEmpty {
                Text(run.summary)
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
                    Label("A2A Cancel: \(run.circuitBreaker.canceledTasksCount)", systemImage: "stop.circle.fill")
                        .foregroundStyle(.red)
                }
            }
            .font(.caption2)

            if !run.stages.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(run.stages) { stage in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                Text("Stage \(stage.stageIndex)")
                                    .font(.caption2.bold())
                                    .foregroundStyle(.purple)
                                Text(stage.name)
                                    .font(.caption2.weight(.semibold))
                                Text(stage.mode == "sequential" ? "串行隔离" : "并行隔离")
                                    .font(.caption2)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(Color.indigo.opacity(0.12))
                                    .foregroundStyle(.indigo)
                                    .clipShape(Capsule())
                                Spacer()
                                Text(stage.status)
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                            }
                            ForEach(stage.tasks) { t in
                                HStack(spacing: 8) {
                                    Text("• \(t.agentName)")
                                        .font(.caption2.weight(.medium))
                                    if let tc = t.testContext {
                                        Text("租户: \(tc.tenantID)")
                                            .font(.system(.caption2, design: .monospaced))
                                            .foregroundStyle(.teal)
                                        Text("前缀: \(tc.dataPrefix)")
                                            .font(.system(.caption2, design: .monospaced))
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    Text("确认 \(t.confirmedCount) / 疑似 \(t.suspectedCount)")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                    Text(t.status)
                                        .font(.caption2)
                                        .foregroundStyle(t.status == "completed" ? .green : (t.status == "skipped_circuit_breaker" || t.status == "canceled" ? .orange : .red))
                                }
                                .padding(.leading, 8)
                            }
                        }
                        .padding(7)
                        .background(Color.secondary.opacity(0.06))
                        .clipShape(RoundedRectangle(cornerRadius: 7))
                    }
                }
            }

            if !run.findings.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text("证据链核验明细 (\(run.findings.count))")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    ForEach(run.findings) { f in
                        QAFindingCardView(finding: f)
                    }
                }
            }
        }
        .padding(12)
        .background(statusColor.opacity(0.05))
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(statusColor.opacity(0.32), lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }

    private func runStatusLabel(_ status: String) -> String {
        switch status {
        case "running": return "运行中"
        case "completed": return "已完成"
        case "aborted_circuit_breaker": return "已熔断中止"
        case "blocked_scope": return "Scope 拦截"
        case "canceled": return "已取消"
        default: return status
        }
    }

    private func runStatusColor(_ status: String) -> Color {
        switch status {
        case "running": return .blue
        case "completed": return .green
        case "aborted_circuit_breaker", "blocked_scope", "failed": return .red
        default: return .orange
        }
    }

    private func presetRow(_ preset: QAPresetItem) -> some View {
        let installedAgent = vm.agents.first {
            (!$0.presetKey.isEmpty && $0.presetKey == preset.presetKey) ||
            $0.name.caseInsensitiveCompare(preset.name) == .orderedSame
        }
        let isOrchestrator = preset.role == "orchestrator"

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 10) {
                Image(systemName: preset.avatar)
                    .font(.title3)
                    .foregroundStyle(isOrchestrator ? .purple : .accentColor)
                    .frame(width: 28, height: 28)
                    .background((isOrchestrator ? Color.purple : Color.accentColor).opacity(0.12))
                    .clipShape(RoundedRectangle(cornerRadius: 7))

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(preset.name)
                            .font(.subheadline.weight(.semibold))
                        if isOrchestrator {
                            Text("总控")
                                .font(.caption2.bold())
                                .padding(.horizontal, 6)
                                .padding(.vertical, 1)
                                .background(Color.purple.opacity(0.16))
                                .foregroundStyle(.purple)
                                .clipShape(Capsule())
                        }
                        if preset.optional {
                            Text("可选")
                                .font(.caption2.bold())
                                .padding(.horizontal, 6)
                                .padding(.vertical, 1)
                                .background(Color.orange.opacity(0.16))
                                .foregroundStyle(.orange)
                                .clipShape(Capsule())
                        }
                        if installedAgent != nil {
                            Label("已就绪", systemImage: "checkmark.circle.fill")
                                .font(.caption2)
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
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                } else {
                    Button("添加") {
                        Task {
                            await vm.ensureQASuite(
                                includeOptional: true,
                                createGroup: false,
                                presetKeys: [preset.presetKey]
                            )
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                    .disabled(vm.isProvisioningQASuite)
                }
            }

            HStack(alignment: .top, spacing: 16) {
                VStack(alignment: .leading, spacing: 3) {
                    Text("典型 Skill 声明")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    HStack(spacing: 4) {
                        ForEach(preset.skills) { sk in
                            Text(sk.id)
                                .font(.system(.caption2, design: .monospaced))
                                .padding(.horizontal, 5)
                                .padding(.vertical, 2)
                                .background(Color.indigo.opacity(0.12))
                                .foregroundStyle(.indigo)
                                .clipShape(RoundedRectangle(cornerRadius: 4))
                        }
                    }
                }

                VStack(alignment: .leading, spacing: 3) {
                    Text("底层工具建议")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(preset.recommendedTools.joined(separator: "、"))
                        .font(.caption2)
                        .foregroundStyle(.primary)
                }

                Spacer(minLength: 8)

                VStack(alignment: .leading, spacing: 3) {
                    Text("产出 Artifact")
                        .font(.caption2.bold())
                        .foregroundStyle(.secondary)
                    Text(preset.outputArtifacts.joined(separator: "、"))
                        .font(.caption2)
                        .foregroundStyle(.primary)
                }
            }
        }
        .padding(12)
        .background(isOrchestrator ? Color.purple.opacity(0.06) : Color.secondary.opacity(0.07))
        .overlay(
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(isOrchestrator ? Color.purple.opacity(0.32) : Color.secondary.opacity(0.16), lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 10))
    }
}
