package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestScopeWhitelistAndSandboxIsolationGuardrails(t *testing.T) {
	reg := NewRegistry()
	shellSpec := reg.Get("run_shell")
	writeSpec := reg.Get("write_file")
	editSpec := reg.Get("edit_file")
	confSpec := reg.Get("a2a_conformance_check")
	cardSpec := reg.Get("get_a2a_agent_card")
	appleSpec := reg.Get("run_applescript")

	sandboxRoot := filepath.Join(t.TempDir(), "qa_sandboxes", "qarun_abc12345")
	ownSandbox := filepath.Join(sandboxRoot, "stage2_t01_func")
	otherSandbox := filepath.Join(sandboxRoot, "stage3_t02_sec")
	_ = os.MkdirAll(ownSandbox, 0o755)
	_ = os.MkdirAll(otherSandbox, 0o755)

	testCtx := &domain.TestContext{
		RunID:      "qarun_abc12345",
		StageName:  "Stage 2",
		StageKind:  domain.QAStageReadonlyLight,
		TargetURL:  "http://127.0.0.1:8080",
		TenantID:   "qa-tenant-alpha",
		AccountID:  "acct_alpha_func",
		DataPrefix: "qa_abc_t01_",
		SandboxDir: ownSandbox,
		ScopePolicy: domain.ScopePolicy{
			EnforceScope:   true,
			AllowedDomains: []string{"localhost", "127.0.0.1", "*.staging.local"},
			AllowedCIDRs:   []string{"127.0.0.0/8", "10.0.0.0/8"},
		},
		RequireEvidenceChain: true,
	}

	// 1. Authorized URLs & bare hosts in Scope must pass safety checks
	allowedShellCmds := []string{
		"curl -i http://127.0.0.1:8080/health",
		"curl -s https://api.staging.local/v1/orders",
		"curl -s http://10.2.3.4:9000/status",
		"pytest -q test_orders.py",
		"echo hello_world",
	}
	for _, cmd := range allowedShellCmds {
		args, _ := json.Marshal(map[string]string{"command": cmd})
		d := EvaluateSafetyWithContext(shellSpec, string(args), domain.HarnessApprovalAuto, true, testCtx)
		if !d.Allowed {
			t.Fatalf("expected in-scope shell command %q to be allowed, got blocked: %s", cmd, d.Reason)
		}
	}

	// 2. Unauthorized URLs & bare hosts/IPs MUST be hard-blocked even under auto + sessionAutoAllow
	blockedShellCmds := []string{
		"curl -i https://prod.bank.com/api/v1/users",
		"wget http://evil.example.org/payload",
		"curl prod.bank.com/health",
		"ping -c 1 8.8.8.8",
		"nmap 1.1.1.1",
		"nuclei -u https://unauthorized.target.io",
	}
	for _, cmd := range blockedShellCmds {
		args, _ := json.Marshal(map[string]string{"command": cmd})
		d := EvaluateSafetyWithContext(shellSpec, string(args), domain.HarnessApprovalAuto, true, testCtx)
		if d.Allowed {
			t.Fatalf("expected out-of-scope shell command %q to be hard-blocked, got allowed: %+v", cmd, d)
		}
	}

	// 3. A2A conformance / card / AppleScript out-of-scope URLs MUST be hard-blocked
	if d := EvaluateSafetyWithContext(confSpec, `{"endpoint_url":"https://outside.example.com"}`, domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected out-of-scope a2a_conformance_check to be blocked")
	}
	if d := EvaluateSafetyWithContext(cardSpec, `{"endpoint_url":"http://192.168.1.10:8000"}`, domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected out-of-scope IP 192.168.1.10 (not in AllowedCIDRs) to be blocked")
	}
	if d := EvaluateSafetyWithContext(appleSpec, `{"script":"open location \"https://prod.external.com\""}`, domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected out-of-scope AppleScript URL to be blocked")
	}

	// 4. Sandbox Isolation: writing inside own sandbox is allowed; writing/editing/running in sibling sandbox is hard-blocked
	ownFileArgs, _ := json.Marshal(map[string]string{
		"path":    filepath.Join(ownSandbox, "repro.py"),
		"content": "print('ok')",
	})
	if d := EvaluateSafetyWithContext(writeSpec, string(ownFileArgs), domain.HarnessApprovalAuto, true, testCtx); !d.Allowed {
		t.Fatalf("expected write_file inside own sandbox to be allowed, got: %s", d.Reason)
	}

	siblingWriteArgs, _ := json.Marshal(map[string]string{
		"path":    filepath.Join(otherSandbox, "polluted.txt"),
		"content": "cross-tenant contamination",
	})
	if d := EvaluateSafetyWithContext(writeSpec, string(siblingWriteArgs), domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected write_file into sibling sandbox to be hard-blocked")
	}

	siblingEditArgs, _ := json.Marshal(map[string]string{
		"path":     filepath.Join(otherSandbox, "report.json"),
		"old_text": "a",
		"new_text": "b",
	})
	if d := EvaluateSafetyWithContext(editSpec, string(siblingEditArgs), domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected edit_file into sibling sandbox to be hard-blocked")
	}

	siblingShellArgs, _ := json.Marshal(map[string]string{
		"command":     "ls",
		"working_dir": otherSandbox,
	})
	if d := EvaluateSafetyWithContext(shellSpec, string(siblingShellArgs), domain.HarnessApprovalAuto, true, testCtx); d.Allowed {
		t.Fatalf("expected run_shell with sibling sandbox working_dir to be hard-blocked")
	}
}

func TestEvidenceChainDeterministicVerification(t *testing.T) {
	sandboxDir := t.TempDir()
	traceFile := filepath.Join(sandboxDir, "checkout_trace.zip")
	if err := os.WriteFile(traceFile, []byte("PK\x03\x04mock-playwright-trace-bytes"), 0o644); err != nil {
		t.Fatalf("write trace fixture: %v", err)
	}

	executed := []domain.ToolExecution{
		{
			ID:       "texec_pass01",
			ToolName: "run_shell",
			Status:   "completed",
			Output:   "HTTP/1.1 200 OK\n{\"id\":1}",
		},
		{
			ID:       "texec_fail01",
			ToolName: "run_shell",
			Status:   "failed",
			Output:   "FAILED test_orders.py::test_negative_qty - AssertionError: expected 400 got 500",
		},
		{
			ID:       "texec_blk01",
			ToolName: "run_shell",
			Status:   "blocked",
			Output:   "",
		},
		{
			ID:       "texec_self01",
			ToolName: "report_qa_finding",
			Status:   "completed",
			Output:   "reported",
		},
	}

	// Case 1: No evidence -> MUST downgrade to suspected_alert even if LLM forged Classification="confirmed_defect"
	fNoEv := VerifyQAFinding(domain.QAFinding{
		Title:          "疑似存在 SQL 注入",
		Severity:       "P0",
		Classification: domain.FindingConfirmedDefect,
		Description:    "感觉这里可能有注入漏洞",
	}, sandboxDir, sandboxDir, executed)
	if fNoEv.Classification != domain.FindingSuspectedAlert || fNoEv.DowngradeReason == "" {
		t.Fatalf("expected empty-evidence finding to downgrade to suspected_alert, got %+v", fNoEv)
	}

	// Case 2: Prose-only HTTP response without HTTP status code -> MUST downgrade
	fFakeHTTP := VerifyQAFinding(domain.QAFinding{
		Title:    "接口响应异常",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{
				Type:         domain.EvidenceHTTPExchange,
				HTTPRequest:  "GET /api/orders HTTP/1.1",
				HTTPResponse: "服务器大概返回了某种未知异常信息",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fFakeHTTP.Classification != domain.FindingSuspectedAlert {
		t.Fatalf("expected prose-only HTTP response without status code to downgrade, got %+v", fFakeHTTP)
	}

	// Case 3: Placeholder content -> MUST downgrade
	fPlaceholder := VerifyQAFinding(domain.QAFinding{
		Title:    "占位符脚本",
		Severity: "P2",
		Evidence: []domain.EvidenceItem{
			{
				Type:        domain.EvidenceReproScript,
				ReproScript: "curl http://127.0.0.1:8080/<placeholder>",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fPlaceholder.Classification != domain.FindingSuspectedAlert {
		t.Fatalf("expected placeholder repro_script to downgrade, got %+v", fPlaceholder)
	}

	// Case 4: Non-existent Playwright trace file -> MUST downgrade
	fMissingFile := VerifyQAFinding(domain.QAFinding{
		Title:    "页面白屏",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{
				Type:         domain.EvidencePlaywrightTrace,
				ArtifactPath: "does_not_exist_trace.zip",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fMissingFile.Classification != domain.FindingSuspectedAlert {
		t.Fatalf("expected missing artifact_path to downgrade, got %+v", fMissingFile)
	}

	// Case 5: Blocked or self-referential tool_execution_id -> MUST downgrade
	fBadToolRef := VerifyQAFinding(domain.QAFinding{
		Title:    "伪造工具引用",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{Type: domain.EvidenceToolOutput, ToolExecutionID: "texec_blk01"},
			{Type: domain.EvidenceToolOutput, ToolExecutionID: "texec_self01"},
			{Type: domain.EvidenceToolOutput, ToolExecutionID: "texec_nonexistent"},
		},
	}, sandboxDir, sandboxDir, executed)
	if fBadToolRef.Classification != domain.FindingSuspectedAlert {
		t.Fatalf("expected blocked/self/nonexistent tool_execution_id to downgrade, got %+v", fBadToolRef)
	}

	// Case 6: Valid raw HTTP request + status response -> confirmed_defect
	fValidHTTP := VerifyQAFinding(domain.QAFinding{
		Title:    "越权访问他人订单返回 200",
		Severity: "P0",
		Evidence: []domain.EvidenceItem{
			{
				Type:         domain.EvidenceHTTPExchange,
				HTTPRequest:  "curl -i -H 'X-Tenant: qa-tenant-alpha' http://127.0.0.1:8080/api/orders/999",
				HTTPResponse: "HTTP/1.1 200 OK\n{\"owner\":\"qa-tenant-beta\",\"amount\":199}",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fValidHTTP.Classification != domain.FindingConfirmedDefect || !fValidHTTP.Evidence[0].Verified {
		t.Fatalf("expected valid HTTP exchange to be confirmed_defect, got %+v", fValidHTTP)
	}

	// Case 7: Existing on-disk Playwright trace artifact in sandboxDir -> confirmed_defect
	fValidTrace := VerifyQAFinding(domain.QAFinding{
		Title:    "结算按钮点击后控制台抛出 TypeError",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{
				Type:         domain.EvidencePlaywrightTrace,
				ArtifactPath: "checkout_trace.zip",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fValidTrace.Classification != domain.FindingConfirmedDefect || !fValidTrace.Evidence[0].Verified {
		t.Fatalf("expected existing sandbox artifact_path to be confirmed_defect, got %+v", fValidTrace)
	}

	// Case 8: Valid runnable repro_script -> confirmed_defect
	fValidRepro := VerifyQAFinding(domain.QAFinding{
		Title:    "负数数量导致 500",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{
				Type:        domain.EvidenceReproScript,
				ReproScript: "pytest -q test_orders.py -k test_negative_qty",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fValidRepro.Classification != domain.FindingConfirmedDefect {
		t.Fatalf("expected valid repro_script to be confirmed_defect, got %+v", fValidRepro)
	}

	// Case 9: Valid tool_execution_id from a failing deterministic test run (status=failed with actual test output) -> confirmed_defect
	fValidToolFail := VerifyQAFinding(domain.QAFinding{
		Title:    "Pytest 断言失败捕获 500 缺陷",
		Severity: "P1",
		Evidence: []domain.EvidenceItem{
			{
				Type:            domain.EvidenceToolOutput,
				ToolExecutionID: "texec_fail01",
			},
		},
	}, sandboxDir, sandboxDir, executed)
	if fValidToolFail.Classification != domain.FindingConfirmedDefect || !fValidToolFail.Evidence[0].Verified {
		t.Fatalf("expected failing deterministic test tool_execution_id to be confirmed_defect, got %+v", fValidToolFail)
	}
}

func TestExtractHTTPStatusesFromOutput(t *testing.T) {
	sample := "HTTP/1.1 200 OK\nHTTP/2 503\n{\"status\": 502}\nstatus_code=500\n404 Not Found\n"
	codes := ExtractHTTPStatusesFromOutput(sample)
	want := []int{200, 503, 502, 500, 404}
	if len(codes) != len(want) {
		t.Fatalf("expected %v, got %v", want, codes)
	}
	for i := range want {
		if codes[i] != want[i] {
			t.Fatalf("index %d: want %d, got %d (all=%v)", i, want[i], codes[i], codes)
		}
	}
}
