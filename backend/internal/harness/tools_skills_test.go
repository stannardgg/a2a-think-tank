package harness

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type stubSkillProvider struct {
	promptText  string
	skills      map[string]string
	skillFiles  map[string]map[string]string
	lastAllowed []string
}

func (p *stubSkillProvider) BuildProgressivePrompt(_ context.Context, enabledSkillIDs []string) string {
	p.lastAllowed = append([]string{}, enabledSkillIDs...)
	return p.promptText
}

func (p *stubSkillProvider) ReadSkill(_ context.Context, allowedSkillIDs []string, skillName string) (string, string, []string, error) {
	allowed := false
	for _, id := range allowedSkillIDs {
		if strings.EqualFold(id, skillName) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", "", nil, fmt.Errorf("skill %q not equipped", skillName)
	}
	body, ok := p.skills[skillName]
	if !ok {
		return "", "", nil, fmt.Errorf("skill %q not found", skillName)
	}
	var files []string
	for rel := range p.skillFiles[skillName] {
		files = append(files, rel)
	}
	return body, "/skills/" + skillName, files, nil
}

func (p *stubSkillProvider) ReadSkillFile(_ context.Context, allowedSkillIDs []string, skillName, relPath string, _, _ int) (string, error) {
	allowed := false
	for _, id := range allowedSkillIDs {
		if strings.EqualFold(id, skillName) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("skill %q not equipped", skillName)
	}
	if strings.Contains(relPath, "..") {
		return "", fmt.Errorf("path traversal blocked")
	}
	if m, ok := p.skillFiles[skillName]; ok {
		if body, ok2 := m[relPath]; ok2 {
			return body, nil
		}
	}
	return "", fmt.Errorf("file %q not found", relPath)
}

func TestSkillTools_SafetyExemptUnderAlwaysAskAndTestContext(t *testing.T) {
	reg := NewRegistry()
	loadSpec := reg.Get("load_skill")
	readFileSpec := reg.Get("read_skill_file")
	if loadSpec == nil || readFileSpec == nil {
		t.Fatalf("expected load_skill and read_skill_file in registry")
	}
	if loadSpec.Group != ToolGroupSkills || readFileSpec.Group != ToolGroupSkills {
		t.Fatalf("expected ToolGroupSkills, got %q and %q", loadSpec.Group, readFileSpec.Group)
	}

	qaCtx := &domain.TestContext{
		SandboxDir: t.TempDir(),
		ScopePolicy: domain.ScopePolicy{
			EnforceScope:   true,
			AllowedDomains: []string{"example.com"},
		},
	}

	for _, spec := range []*ToolSpec{loadSpec, readFileSpec} {
		d := EvaluateSafetyWithContext(spec, `{"name":"brainstorming","path":"references/guide.md"}`, domain.HarnessApprovalAlwaysAsk, false, qaCtx)
		if !d.Allowed || d.RequiresApproval || d.EffectiveRisk != RiskRead {
			t.Fatalf("expected %s to be approval-free RiskRead under always_ask + QA TestContext, got %+v", spec.Name, d)
		}
	}
}

func TestSkillTools_RunnerAutoEnablesAndExecutesMockHarness(t *testing.T) {
	reg := NewRegistry()
	approvals := NewApprovalManager()
	runner := NewRunner(reg, approvals, nil, nil, nil)
	runner.newToolModelFn = func(_ context.Context, _ domain.LLMConfig, _ []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		return nil, "mock", nil
	}
	stub := &stubSkillProvider{
		promptText: "[已装备的全局 Skills]\n- brainstorming: brainstorm workflow",
		skills: map[string]string{
			"brainstorming": "# Brainstorming\nAlways ask why first.",
			"secret-skill":  "# Secret\nShould not load.",
		},
		skillFiles: map[string]map[string]string{
			"brainstorming": {
				"references/checklist.md": "1. Verify intent\n2. Write design",
			},
		},
	}
	runner.SetSkillProvider(stub)

	agent := &domain.Agent{
		ID:           "agent_test_skills",
		Name:         "架构专家",
		GlobalSkills: []string{"brainstorming"},
	}

	// Even with approval_policy = always_ask and ToolGroups excluding "skills",
	// Runner must auto-enable ToolGroupSkills and run load_skill + read_skill_file without hanging for approval.
	req := RunRequest{
		ConversationID: "conv_1",
		MessageID:      "msg_1",
		TaskRunID:      "run_1",
		Agent:          agent,
		LLMConfig:      domain.LLMConfig{Provider: "mock"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAlwaysAsk,
			MaxSteps:       5,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{
				Role: "user",
				Parts: []domain.Part{
					{
						Kind: "text",
						Text: "[HARNESS_CALL:load_skill:{\"name\":\"brainstorming\"}]\n" +
							"[HARNESS_CALL:read_skill_file:{\"name\":\"brainstorming\",\"path\":\"references/checklist.md\"}]\n" +
							"[HARNESS_CALL:load_skill:{\"name\":\"secret-skill\"}]",
					},
				},
			},
		},
	}

	var events []ToolEvent
	reply, err := runner.Run(context.Background(), req, Callbacks{
		OnToolEvent: func(ev ToolEvent) error {
			events = append(events, ev)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("runner.Run failed: %v", err)
	}
	if !strings.Contains(reply, "Always ask why first.") {
		t.Fatalf("expected load_skill output in reply, got: %s", reply)
	}
	if !strings.Contains(reply, "Verify intent") {
		t.Fatalf("expected read_skill_file output in reply, got: %s", reply)
	}
	if strings.Contains(reply, "Should not load.") {
		t.Fatalf("unequipped secret-skill must not be loaded, got: %s", reply)
	}
	if !strings.Contains(reply, "not equipped") {
		t.Fatalf("expected authorization error for secret-skill, got: %s", reply)
	}
	for _, ev := range events {
		if ev.EventType == "tool_approval_required" {
			t.Fatalf("skill tools must never trigger approval prompt, got event: %+v", ev)
		}
	}
}
