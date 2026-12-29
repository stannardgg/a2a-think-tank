package service

import (
	"context"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"sort"
	"strings"
)

type plannedQATask struct {
	agentRef   string
	agentID    string
	agentName  string
	slug       string
	skill      string
	task       string
	target     *domain.Agent
	resolveErr string
}

type plannedQAStage struct {
	name  string
	kind  domain.QAStageKind
	mode  string // parallel | sequential
	tasks []plannedQATask
}

func (g *QAGovernanceService) buildStages(ctx context.Context, policy domain.QAGuardrailPolicy, req harness.StagedQAPlanRequest) ([]plannedQAStage, error) {
	resolveTask := func(in harness.QAPlanTaskInput) plannedQATask {
		pt := plannedQATask{
			agentRef:  strings.TrimSpace(in.Agent),
			agentName: strings.TrimSpace(in.Agent),
			slug:      strings.TrimSpace(in.Agent),
			skill:     strings.TrimSpace(in.Skill),
			task:      strings.TrimSpace(in.Task),
		}
		if pt.agentRef == "" {
			pt.resolveErr = "未指定专家 Agent"
			return pt
		}
		ag, err := g.agentSvc.FindByIDOrName(ctx, pt.agentRef)
		if err != nil {
			pt.resolveErr = "未找到目标专家 Agent: " + err.Error()
			return pt
		}
		if ag.ID == req.CallerAgentID {
			pt.resolveErr = "禁止总控 Agent 自我递归派单"
			return pt
		}
		if ag.Status == domain.AgentStatusDisabled {
			pt.resolveErr = "目标 Agent 当前处于停用状态"
			return pt
		}
		pt.target = ag
		pt.agentID = ag.ID
		pt.agentName = ag.Name
		if ag.PresetKey != "" {
			pt.slug = ag.PresetKey
		} else {
			pt.slug = ag.ID
		}
		return pt
	}

	if len(req.Stages) > 0 {
		out := make([]plannedQAStage, 0, len(req.Stages))
		for idx, st := range req.Stages {
			if len(st.Tasks) == 0 {
				continue
			}
			kind := normalizeStageKind(st.Kind)
			mode := strings.ToLower(strings.TrimSpace(st.Mode))
			if mode != "parallel" && mode != "sequential" {
				if kind == domain.QAStageIntrusiveHeavy && policy.IsolateHeavySequential {
					mode = "sequential"
				} else {
					mode = "parallel"
				}
			}
			// Always enforce sequential isolation for heavy/intrusive stage when policy demands it.
			if kind == domain.QAStageIntrusiveHeavy && policy.IsolateHeavySequential {
				mode = "sequential"
			}
			name := strings.TrimSpace(st.Name)
			if name == "" {
				name = defaultStageName(kind, idx+1)
			}
			tasks := make([]plannedQATask, 0, len(st.Tasks))
			for _, t := range st.Tasks {
				tasks = append(tasks, resolveTask(t))
			}
			out = append(out, plannedQAStage{
				name:  name,
				kind:  kind,
				mode:  mode,
				tasks: tasks,
			})
		}
		if policy.StagedExecution {
			sort.SliceStable(out, func(i, j int) bool {
				return stageKindOrder(out[i].kind) < stageKindOrder(out[j].kind)
			})
		}
		return out, nil
	}

	// Auto-partition flat tasks into Stage 1 (analysis) -> Stage 2 (readonly_light) -> Stage 3 (intrusive_heavy).
	resolved := make([]plannedQATask, 0, len(req.Tasks))
	for _, t := range req.Tasks {
		resolved = append(resolved, resolveTask(t))
	}
	if len(resolved) == 0 {
		return nil, nil
	}

	if !policy.StagedExecution {
		return []plannedQAStage{
			{
				name:  "并行隔离执行阶段",
				kind:  domain.QAStageReadonlyLight,
				mode:  "parallel",
				tasks: resolved,
			},
		}, nil
	}

	var stage1, stage2, stage3 []plannedQATask
	for _, pt := range resolved {
		switch classifyTaskStageKind(pt) {
		case domain.QAStageAnalysis:
			stage1 = append(stage1, pt)
		case domain.QAStageIntrusiveHeavy:
			stage3 = append(stage3, pt)
		default:
			stage2 = append(stage2, pt)
		}
	}

	var out []plannedQAStage
	if len(stage1) > 0 {
		out = append(out, plannedQAStage{
			name:  "Stage 1 · 变更与协议基线分析（只读）",
			kind:  domain.QAStageAnalysis,
			mode:  "parallel",
			tasks: stage1,
		})
	}
	if len(stage2) > 0 {
		out = append(out, plannedQAStage{
			name:  "Stage 2 · 只读/轻量级功能与 UI 并行测试",
			kind:  domain.QAStageReadonlyLight,
			mode:  "parallel",
			tasks: stage2,
		})
	}
	if len(stage3) > 0 {
		heavyMode := "parallel"
		if policy.IsolateHeavySequential {
			heavyMode = "sequential"
		}
		out = append(out, plannedQAStage{
			name:  "Stage 3 · 破坏性安全扫描与高负载压测（串行隔离）",
			kind:  domain.QAStageIntrusiveHeavy,
			mode:  heavyMode,
			tasks: stage3,
		})
	}
	return out, nil
}

func classifyTaskStageKind(pt plannedQATask) domain.QAStageKind {
	skillLower := strings.ToLower(pt.skill)
	nameLower := strings.ToLower(pt.agentName)
	preset := ""
	if pt.target != nil {
		preset = pt.target.PresetKey
	}

	// Stage 3: Intrusive / Heavy (security active scans, load testing, chaos injection)
	if preset == PresetKeyQASecurityCompliance || preset == PresetKeyQAPerformance {
		return domain.QAStageIntrusiveHeavy
	}
	switch skillLower {
	case "auth_bypass_check", "owasp_top10_scan", "load_test", "chaos_latency_inject":
		return domain.QAStageIntrusiveHeavy
	}
	if strings.Contains(nameLower, "安全") || strings.Contains(nameLower, "性能") ||
		strings.Contains(nameLower, "压测") || strings.Contains(nameLower, "security") ||
		strings.Contains(nameLower, "performance") || strings.Contains(nameLower, "load") ||
		strings.Contains(nameLower, "chaos") {
		return domain.QAStageIntrusiveHeavy
	}

	// Stage 1: Read-only baseline / diff / conformance analysis
	if preset == PresetKeyQACodeRegression || preset == PresetKeyQAA2AConformance {
		return domain.QAStageAnalysis
	}
	switch skillLower {
	case "diff_impact_test", "a2a_conformance_check":
		return domain.QAStageAnalysis
	}
	if strings.Contains(nameLower, "回归") || strings.Contains(nameLower, "合规") ||
		strings.Contains(nameLower, "regression") || strings.Contains(nameLower, "conformance") {
		return domain.QAStageAnalysis
	}

	// Stage 2: Readonly / lightweight functional & UI testing
	return domain.QAStageReadonlyLight
}

func normalizeStageKind(k domain.QAStageKind) domain.QAStageKind {
	switch k {
	case domain.QAStageAnalysis, domain.QAStageReadonlyLight, domain.QAStageIntrusiveHeavy:
		return k
	default:
		return domain.QAStageReadonlyLight
	}
}

func stageKindOrder(k domain.QAStageKind) int {
	switch k {
	case domain.QAStageAnalysis:
		return 1
	case domain.QAStageReadonlyLight:
		return 2
	case domain.QAStageIntrusiveHeavy:
		return 3
	default:
		return 2
	}
}

func defaultStageName(k domain.QAStageKind, idx int) string {
	switch k {
	case domain.QAStageAnalysis:
		return fmt.Sprintf("Stage %d · 基线与影响面分析", idx)
	case domain.QAStageIntrusiveHeavy:
		return fmt.Sprintf("Stage %d · 破坏性安全与压测隔离", idx)
	default:
		return fmt.Sprintf("Stage %d · 轻量级并行测试", idx)
	}
}

func buildScopedSpecialistPrompt(task plannedQATask, tc *domain.TestContext) string {
	var b strings.Builder
	if task.skill != "" {
		b.WriteString(fmt.Sprintf("[指定调用 Skill: %s]\n", task.skill))
	}
	if tc != nil {
		b.WriteString(fmt.Sprintf("[TestContext 隔离上下文] RunID=%s | Stage=%s | Tenant=%s | Account=%s | DataPrefix=%s | Sandbox=%s\n",
			tc.RunID, tc.StageName, tc.TenantID, tc.AccountID, tc.DataPrefix, tc.SandboxDir))
		if tc.TargetURL != "" {
			b.WriteString(fmt.Sprintf("[授权目标] %s\n", tc.TargetURL))
		}
	}
	b.WriteString(task.task)
	return b.String()
}

func computeStageStatus(tasks []domain.QAStageTaskResult, tripped bool, canceled bool) string {
	if tripped {
		return "aborted_circuit_breaker"
	}
	if canceled {
		return "canceled"
	}
	failed := 0
	for _, t := range tasks {
		if t.Status != "completed" {
			failed++
		}
	}
	if failed == 0 {
		return "completed"
	}
	if failed == len(tasks) {
		return "failed"
	}
	return "partial_failed"
}

func countTotalTasks(stages []domain.QAStageSummary) int {
	n := 0
	for _, st := range stages {
		n += len(st.Tasks)
	}
	return n
}
