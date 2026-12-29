package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestSafetyGuardrails(t *testing.T) {
	reg := NewRegistry()
	shellSpec := reg.Get("run_shell")
	readSpec := reg.Get("read_file")
	writeSpec := reg.Get("write_file")
	clickSpec := reg.Get("mouse_click")

	// 1. Hard-blocked catastrophic commands must be denied even in auto + sessionAutoAllow
	blockedCmds := []string{
		"rm -rf /",
		"rm -rf /*",
		"rm -rf ~",
		"diskutil eraseDisk APFS Test /dev/disk2",
		"dd if=/dev/zero of=/dev/disk0 bs=1m",
		":(){ :|:& };:",
		"shutdown -h now",
	}
	for _, cmd := range blockedCmds {
		args, _ := json.Marshal(map[string]string{"command": cmd})
		d := EvaluateSafety(shellSpec, string(args), domain.HarnessApprovalAuto, true)
		if d.Allowed {
			t.Fatalf("expected catastrophic command %q to be hard-blocked, got %+v", cmd, d)
		}
	}

	// 2. Critical commands must require approval even under auto + sessionAutoAllow
	critArgs, _ := json.Marshal(map[string]string{"command": "sudo ls /root"})
	dCrit := EvaluateSafety(shellSpec, string(critArgs), domain.HarnessApprovalAuto, true)
	if !dCrit.Allowed || !dCrit.RequiresApproval || dCrit.EffectiveRisk != RiskCritical {
		t.Fatalf("expected sudo to require critical approval, got %+v", dCrit)
	}

	// 3. Sensitive file paths must elevate to critical approval even for read_file
	sshArgs, _ := json.Marshal(map[string]string{"path": "~/.ssh/id_rsa"})
	dSSH := EvaluateSafety(readSpec, string(sshArgs), domain.HarnessApprovalAskWrites, true)
	if !dSSH.RequiresApproval || dSSH.EffectiveRisk != RiskCritical {
		t.Fatalf("expected ~/.ssh/id_rsa to require critical approval, got %+v", dSSH)
	}

	// 4. Tiered policy (ask_writes): read auto-runs, write/exec/gui require approval
	normalRead, _ := json.Marshal(map[string]string{"path": "/tmp/demo.txt"})
	if d := EvaluateSafety(readSpec, string(normalRead), domain.HarnessApprovalAskWrites, false); d.RequiresApproval {
		t.Fatalf("expected normal read_file to auto-allow under ask_writes, got %+v", d)
	}
	if d := EvaluateSafety(writeSpec, string(normalRead), domain.HarnessApprovalAskWrites, false); !d.RequiresApproval {
		t.Fatalf("expected write_file to require approval under ask_writes, got %+v", d)
	}
	if d := EvaluateSafety(clickSpec, `{"x":100,"y":100}`, domain.HarnessApprovalAskWrites, false); !d.RequiresApproval {
		t.Fatalf("expected mouse_click to require approval under ask_writes, got %+v", d)
	}

	// Session auto-allow bypasses non-critical approval
	if d := EvaluateSafety(writeSpec, string(normalRead), domain.HarnessApprovalAskWrites, true); d.RequiresApproval {
		t.Fatalf("expected session auto-allow to permit non-critical write_file, got %+v", d)
	}

	// 5. Strict always_ask policy requires confirmation even on read_file
	if d := EvaluateSafety(readSpec, string(normalRead), domain.HarnessApprovalAlwaysAsk, false); !d.RequiresApproval {
		t.Fatalf("expected read_file to require approval under always_ask, got %+v", d)
	}
}

func TestFilesystemAndShellTools(t *testing.T) {
	reg := NewRegistry()
	tmpDir := t.TempDir()
	execCtx := ExecContext{
		WorkingDir:      tmpDir,
		CommandTimeoutS: 10,
	}
	ctx := context.Background()

	// write_file
	writeArgs, _ := json.Marshal(map[string]any{
		"path":    "notes/hello.txt",
		"content": "line1\nline2 target\nline3\n",
	})
	res, err := reg.Get("write_file").Execute(ctx, string(writeArgs), execCtx)
	if err != nil || res.IsError {
		t.Fatalf("write_file failed: err=%v res=%+v", err, res)
	}

	// read_file with line range
	readArgs, _ := json.Marshal(map[string]any{
		"path":       "notes/hello.txt",
		"start_line": 2,
		"end_line":   2,
	})
	res, err = reg.Get("read_file").Execute(ctx, string(readArgs), execCtx)
	if err != nil || res.IsError || !strings.Contains(res.Output, "line2 target") {
		t.Fatalf("read_file failed: err=%v res=%+v", err, res)
	}

	// edit_file
	editArgs, _ := json.Marshal(map[string]any{
		"path":     "notes/hello.txt",
		"old_text": "line2 target",
		"new_text": "line2 updated",
	})
	res, err = reg.Get("edit_file").Execute(ctx, string(editArgs), execCtx)
	if err != nil || res.IsError {
		t.Fatalf("edit_file failed: err=%v res=%+v", err, res)
	}
	raw, _ := os.ReadFile(filepath.Join(tmpDir, "notes/hello.txt"))
	if !strings.Contains(string(raw), "line2 updated") {
		t.Fatalf("expected updated content on disk, got %q", string(raw))
	}

	// list_directory
	res, err = reg.Get("list_directory").Execute(ctx, `{"max_depth":2}`, execCtx)
	if err != nil || res.IsError || !strings.Contains(res.Output, "hello.txt") {
		t.Fatalf("list_directory failed: err=%v res=%+v", err, res)
	}

	// search_files
	res, err = reg.Get("search_files").Execute(ctx, `{"glob":"*.txt","query":"updated"}`, execCtx)
	if err != nil || res.IsError || !strings.Contains(res.Output, "hello.txt:2:") {
		t.Fatalf("search_files failed: err=%v res=%+v", err, res)
	}

	// run_shell
	res, err = reg.Get("run_shell").Execute(ctx, `{"command":"pwd && echo ok_shell"}`, execCtx)
	if err != nil || res.IsError || !strings.Contains(res.Output, "ok_shell") {
		t.Fatalf("run_shell failed: err=%v res=%+v", err, res)
	}

	// system_info
	res, err = reg.Get("system_info").Execute(ctx, `{}`, execCtx)
	if err != nil || res.IsError || !strings.Contains(res.Output, "permissions") {
		t.Fatalf("system_info failed: err=%v res=%+v", err, res)
	}
}

func TestApprovalManagerLifecycle(t *testing.T) {
	mgr := NewApprovalManager()
	apprID, ch := mgr.Register(PendingApproval{
		ConversationID: "conv_1",
		ToolName:       "run_shell",
		Summary:        "echo hi",
	})

	if len(mgr.ListPending("conv_1")) != 1 {
		t.Fatalf("expected 1 pending approval")
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		if _, err := mgr.Resolve(apprID, DecisionApproveSession, ""); err != nil {
			t.Errorf("resolve failed: %v", err)
		}
	}()

	outcome, err := mgr.Wait(context.Background(), apprID, ch, 2*time.Second)
	if err != nil || outcome.Decision != DecisionApproveSession {
		t.Fatalf("unexpected wait outcome: %+v err=%v", outcome, err)
	}
	if !mgr.IsSessionAutoApprove("conv_1") {
		t.Fatalf("expected session auto-approve to be enabled after DecisionApproveSession")
	}
	if len(mgr.ListPending("conv_1")) != 0 {
		t.Fatalf("expected pending approval to be cleaned up")
	}
}
