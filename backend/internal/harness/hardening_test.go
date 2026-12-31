package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

func TestSandboxIsolationResolvesSymlinksAndShellCommandPaths(t *testing.T) {
	root := t.TempDir()
	runDir := filepath.Join(root, "qa_sandboxes", "run1")
	sandboxA := filepath.Join(runDir, "agentA")
	sandboxB := filepath.Join(runDir, "agentB")
	if err := os.MkdirAll(sandboxA, 0o755); err != nil {
		t.Fatalf("mkdir sandboxA: %v", err)
	}
	if err := os.MkdirAll(sandboxB, 0o755); err != nil {
		t.Fatalf("mkdir sandboxB: %v", err)
	}
	if err := os.Symlink(sandboxB, filepath.Join(sandboxA, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	testCtx := &domain.TestContext{
		RunID:      "run1",
		SandboxDir: sandboxA,
		ScopePolicy: domain.ScopePolicy{
			EnforceScope:   false,
			AllowedDomains: []string{"*"},
		},
	}

	writeSpec := &ToolSpec{Name: "write_file", Group: ToolGroupFilesystem, BaseRisk: RiskWrite}
	// 1. Symlink inside own sandbox pointing at sibling sandbox must be blocked.
	args := `{"path":` + quoteJSON(filepath.Join(sandboxA, "escape", "pwn.txt")) + `,"content":"x"}`
	decision := EvaluateSafetyWithContext(writeSpec, args, domain.HarnessApprovalAuto, true, testCtx)
	if decision.Allowed {
		t.Fatalf("expected symlink escape to be blocked, got allowed")
	}
	if !strings.Contains(decision.Reason, "环境隔离") {
		t.Fatalf("expected sandbox isolation reason, got %q", decision.Reason)
	}

	// 2. run_shell command body referencing a sibling sandbox path must be blocked.
	shellSpec := &ToolSpec{Name: "run_shell", Group: ToolGroupShell, BaseRisk: RiskExec}
	cmd := `cat ` + filepath.Join(sandboxB, "secret.txt")
	shellArgs := `{"command":` + quoteJSON(cmd) + `}`
	decision = EvaluateSafetyWithContext(shellSpec, shellArgs, domain.HarnessApprovalAuto, true, testCtx)
	if decision.Allowed {
		t.Fatalf("expected cross-sandbox shell command to be blocked, got allowed")
	}
}

func TestSensitivePathResolvesSymlinks(t *testing.T) {
	root := t.TempDir()
	sshDir := filepath.Join(root, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}
	keyPath := filepath.Join(sshDir, "id_rsa")
	if err := os.WriteFile(keyPath, []byte("dummy"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	linkDir := filepath.Join(root, "harmless")
	if err := os.Symlink(sshDir, linkDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if !isSensitivePath(filepath.Join(linkDir, "id_rsa")) {
		t.Fatalf("expected symlinked sensitive path to be detected")
	}
	readSpec := &ToolSpec{Name: "read_file", Group: ToolGroupFilesystem, BaseRisk: RiskRead}
	args := `{"path":` + quoteJSON(filepath.Join(linkDir, "id_rsa")) + `}`
	decision := EvaluateSafetyWithContext(readSpec, args, domain.HarnessApprovalAuto, true, nil)
	if !decision.RequiresApproval || decision.EffectiveRisk != RiskCritical {
		t.Fatalf("expected critical approval for symlinked sensitive path, got %+v", decision)
	}
}

func TestSanitizedShellEnvStripsCredentials(t *testing.T) {
	t.Setenv("THINKTANK_AUTH_TOKEN", "secret-token")
	t.Setenv("THINKTANK_LLM_API_KEY", "secret-llm-key")
	t.Setenv("CUSTOM_API_KEY", "secret-custom")
	t.Setenv("SAFE_HARNESS_VAR", "keep-me")
	env := sanitizedShellEnv(map[string]string{"QA_RUN_ID": "run1"})
	joined := strings.Join(env, "\n")
	for _, forbidden := range []string{"THINKTANK_AUTH_TOKEN", "THINKTANK_LLM_API_KEY", "CUSTOM_API_KEY"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("expected %s to be stripped from shell env", forbidden)
		}
	}
	if !strings.Contains(joined, "SAFE_HARNESS_VAR=keep-me") {
		t.Fatalf("expected non-sensitive env var to be preserved")
	}
	if !strings.Contains(joined, "QA_RUN_ID=run1") {
		t.Fatalf("expected explicit extra env var to be present")
	}
}

func TestCappedBufferAndUTF8SafeTruncation(t *testing.T) {
	buf := newCappedBuffer(1024)
	chunk := []byte(strings.Repeat("中", 500)) // 1500 bytes, multi-byte UTF-8
	if _, err := buf.Write(chunk); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := buf.String()
	if !utf8.ValidString(out) {
		t.Fatalf("capped buffer output is not valid UTF-8")
	}
	if !strings.Contains(out, "已省略") {
		t.Fatalf("expected omission marker for oversized output")
	}

	raw := strings.Repeat("中文输出测试", 500)
	truncated := truncateOutput(raw, 1000)
	if !utf8.ValidString(truncated) {
		t.Fatalf("truncateOutput produced invalid UTF-8")
	}
	if !strings.Contains(truncated, "已省略") {
		t.Fatalf("expected omission marker from truncateOutput")
	}
}

func TestCompactHarnessMessagesFoldsStaleImages(t *testing.T) {
	bigBase64 := strings.Repeat("A", 4000)
	imgMsg := func() *schema.Message {
		return &schema.Message{
			Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{
				{Type: schema.ChatMessagePartTypeText, Text: "[Harness 视觉观察]"},
				{
					Type: schema.ChatMessagePartTypeImageURL,
					Image: &schema.MessageInputImage{
						MessagePartCommon: schema.MessagePartCommon{URL: strPtr("data:image/jpeg;base64," + bigBase64)},
					},
				},
			},
		}
	}
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		schema.UserMessage("user"),
		imgMsg(),
		schema.AssistantMessage("step", nil),
		imgMsg(),
		schema.ToolMessage("recent tool", "call1"),
		imgMsg(),
	}
	compacted, saved := compactHarnessMessages(msgs, 6000)
	if saved <= 0 {
		t.Fatalf("expected image folding to reclaim context budget, saved=%d", saved)
	}
	if len(compacted) != len(msgs) {
		t.Fatalf("expected message count preserved, got %d", len(compacted))
	}
	// Trailing 4 messages must remain untouched (images intact).
	last := compacted[len(compacted)-1]
	if len(last.UserInputMultiContent) != 2 || last.UserInputMultiContent[1].Type != schema.ChatMessagePartTypeImageURL {
		t.Fatalf("expected most recent screenshot to be preserved, got %+v", last.UserInputMultiContent)
	}
	// Oldest multimodal observation (index 2) should be folded into text placeholder.
	folded := compacted[2]
	for _, p := range folded.UserInputMultiContent {
		if p.Type == schema.ChatMessagePartTypeImageURL {
			t.Fatalf("expected stale image to be folded, got %+v", folded.UserInputMultiContent)
		}
	}
}

func strPtr(s string) *string { return &s }

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestHarnessContextBudgetScalesWithTokens(t *testing.T) {
	if got := harnessContextRuneBudget(0); got != 360000 {
		t.Fatalf("expected default 240K-token budget → 360000 rune-weight, got %d", got)
	}
	if got := harnessContextRuneBudget(300000); got != 450000 {
		t.Fatalf("expected 300K-token budget → 450000 rune-weight, got %d", got)
	}
	if got := harnessSummaryTranscriptBudget(0); got != 180000 {
		t.Fatalf("expected default transcript budget 180000 runes, got %d", got)
	}
	if got := harnessSummaryTranscriptBudget(120000); got != 90000 {
		t.Fatalf("expected 120K-token transcript budget 90000 runes, got %d", got)
	}

	// A trace that would have exceeded the legacy 32K rune cap must survive under the new budget.
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		schema.UserMessage("user"),
	}
	for i := 0; i < 8; i++ {
		msgs = append(msgs, schema.ToolMessage(strings.Repeat("工具输出", 2000), fmt.Sprintf("call%d", i)))
	}
	msgs = append(msgs, schema.AssistantMessage("recent", nil))
	compacted, saved := compactHarnessMessages(msgs, harnessContextRuneBudget(0))
	if saved != 0 {
		t.Fatalf("expected trace under new default budget to be preserved, saved=%d", saved)
	}
	if len(compacted) != len(msgs) {
		t.Fatalf("expected message count preserved")
	}
	// The legacy 32K rune budget would still trigger compaction on the same trace.
	_, legacySaved := compactHarnessMessages(msgs, 32000)
	if legacySaved <= 0 {
		t.Fatalf("expected legacy 32K budget to trim the same trace")
	}
}
