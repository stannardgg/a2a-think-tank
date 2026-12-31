package harness

import (
	"encoding/json"
	"net"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// SafetyDecision represents the pre-execution security verdict for a tool call.
type SafetyDecision struct {
	Allowed          bool
	RequiresApproval bool
	EffectiveRisk    RiskLevel
	Reason           string
}

var hardBlockedShellPatterns = []*regexp.Regexp{
	// Root / home recursive force wipe
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(/\s*$|/\*|~/?(\s|$)|\$HOME/?(\s|$)|"\$HOME"/?)`),
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r[a-z]*\s+(/\s*$|/\*|~/?(\s|$)|\$HOME/?(\s|$)|"\$HOME"/?)`),
	// Disk format / erase / raw overwrite
	regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`),
	regexp.MustCompile(`(?i)\bdiskutil\s+(eraseDisk|eraseVolume|zeroDisk|randomDisk|partitionDisk)\b`),
	regexp.MustCompile(`(?i)\bdd\b.*\bof=/dev/(r?disk|sd|nvme)`),
	// Fork bomb
	regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;`),
	// Power / boot / SIP tampering
	regexp.MustCompile(`(?i)\b(shutdown|reboot|halt|poweroff)\b`),
	regexp.MustCompile(`(?i)\bcsrutil\s+disable\b`),
	regexp.MustCompile(`(?i)\bnvram\s+-c\b`),
	// Global root permission destruction
	regexp.MustCompile(`(?i)\bchmod\s+-R\s+777\s+/\s*$`),
}

var criticalShellPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bsudo\b`),
	regexp.MustCompile(`(?i)\brm\s+-[a-z]*r`),
	regexp.MustCompile(`(?i)(curl|wget)\b[^|]*\|\s*(sh|bash|zsh)\b`),
	regexp.MustCompile(`(?i)\bkillall\b|\bpkill\s+-9\b`),
	regexp.MustCompile(`(?i)\blaunchctl\s+(unload|remove|bootout)\b`),
	regexp.MustCompile(`(?i)\bdefaults\s+delete\b`),
	regexp.MustCompile(`(?i)\bgit\s+push\s+.*(--force|-f)\b`),
	regexp.MustCompile(`(?i)\bgit\s+reset\s+--hard\b`),
}

var sensitivePathMarkers = []string{
	"/.ssh/id_",
	"/.ssh/authorized_keys",
	"/.aws/credentials",
	"/.gnupg/",
	"/library/keychains/",
	"/etc/sudoers",
	"/etc/shadow",
	"/etc/master.passwd",
	"/.netrc",
	// Local application secrets: master encryption key and the SQLite database holding
	// encrypted API keys and conversation history.
	"/.secret.key",
	"/thinktank.db",
}

var networkCommandSet = map[string]bool{
	"curl": true, "wget": true, "http": true, "https": true,
	"ping": true, "nc": true, "ncat": true, "nmap": true,
	"ssh": true, "dig": true, "nslookup": true,
	"nuclei": true, "wrk": true, "hey": true, "ab": true,
	"sqlmap": true, "nikto": true, "ffuf": true, "gobuster": true,
}

var nonHostFileExtensions = map[string]bool{
	".py": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true,
	".go": true, ".sh": true, ".zsh": true, ".bash": true, ".rb": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".xml": true,
	".txt": true, ".md": true, ".log": true, ".out": true, ".csv": true,
	".html": true, ".css": true, ".sql": true, ".zip": true, ".png": true,
	".jpg": true, ".jpeg": true, ".pdf": true, ".env": true, ".conf": true,
	".cfg": true, ".ini": true, ".key": true, ".pem": true, ".crt": true,
}

var bareHostPattern = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,24}(?::\d{1,5})?(?:/.*)?$`)

// EvaluateSafety checks a tool invocation against hard safety denylists, sensitive paths,
// and the agent's approval policy (plus any per-session auto-allow override).
func EvaluateSafety(spec *ToolSpec, argsJSON string, policy domain.HarnessApprovalPolicy, sessionAutoAllow bool) SafetyDecision {
	return EvaluateSafetyWithContext(spec, argsJSON, policy, sessionAutoAllow, nil)
}

// EvaluateSafetyWithContext additionally enforces the orchestrator Scope Whitelist and sandbox
// isolation boundaries when running inside a QA TestContext.
func EvaluateSafetyWithContext(spec *ToolSpec, argsJSON string, policy domain.HarnessApprovalPolicy, sessionAutoAllow bool, testCtx *domain.TestContext) SafetyDecision {
	if spec == nil {
		return SafetyDecision{
			Allowed:       false,
			EffectiveRisk: RiskCritical,
			Reason:        "未知工具",
		}
	}

	// Equipped global skill read tools are strictly read-only within user-authorized skill dirs
	// and never require interactive approval prompts (even under always_ask or QA TestContext).
	if spec.Group == ToolGroupSkills {
		return SafetyDecision{
			Allowed:          true,
			RequiresApproval: false,
			EffectiveRisk:    RiskRead,
		}
	}

	effectiveRisk := spec.BaseRisk

	// Inspect command/script payloads for hard-blocked or critical operations.
	var args map[string]any
	_ = json.Unmarshal([]byte(argsJSON), &args)

	// Enforce Scope Whitelist whenever an active TestContext specifies ScopePolicy.EnforceScope.
	if testCtx != nil && testCtx.ScopePolicy.EnforceScope {
		if reason := checkToolScopeViolation(spec.Name, args, testCtx.ScopePolicy); reason != "" {
			return SafetyDecision{
				Allowed:       false,
				EffectiveRisk: RiskCritical,
				Reason:        reason,
			}
		}
	}

	// Enforce per-specialist sandbox isolation so one specialist cannot contaminate sibling sandboxes.
	if testCtx != nil && strings.TrimSpace(testCtx.SandboxDir) != "" {
		if reason := checkSandboxIsolationViolation(spec.Name, args, testCtx.SandboxDir); reason != "" {
			return SafetyDecision{
				Allowed:       false,
				EffectiveRisk: RiskCritical,
				Reason:        reason,
			}
		}
	}

	if spec.Name == "run_shell" {
		cmdStr, _ := args["command"].(string)
		trimmed := strings.TrimSpace(cmdStr)
		for _, re := range hardBlockedShellPatterns {
			if re.MatchString(trimmed) {
				return SafetyDecision{
					Allowed:       false,
					EffectiveRisk: RiskCritical,
					Reason:        "高危系统破坏命令已被安全护栏硬性拦截: " + trimmed,
				}
			}
		}
		for _, re := range criticalShellPatterns {
			if re.MatchString(trimmed) {
				effectiveRisk = RiskCritical
				break
			}
		}
	}

	if spec.Name == "run_applescript" {
		scriptStr, _ := args["script"].(string)
		langStr, _ := args["language"].(string)
		lower := strings.ToLower(scriptStr)
		// JXA exposes doShellScript() which bypasses AppleScript's own shell-script guardrails and
		// the run_shell safety checks; block it outright regardless of approval policy.
		if isJXAScript(langStr, scriptStr) && strings.Contains(strings.ReplaceAll(lower, " ", ""), "doshellscript") {
			return SafetyDecision{
				Allowed:       false,
				EffectiveRisk: RiskCritical,
				Reason:        "禁止在 JXA 脚本中调用 doShellScript 执行 Shell 命令；请改用 run_shell 工具（受完整安全护栏约束）",
			}
		}
		if strings.Contains(lower, "do shell script") && (strings.Contains(lower, "administrator privileges") || strings.Contains(lower, "rm -rf")) {
			effectiveRisk = RiskCritical
		}
	}

	// Check sensitive file paths for filesystem tools.
	if spec.Group == ToolGroupFilesystem {
		if pathStr, ok := args["path"].(string); ok && pathStr != "" {
			if isSensitivePath(pathStr) {
				effectiveRisk = RiskCritical
			}
		}
	}

	// Apply policy rules:
	// 1. Critical operations ALWAYS require manual confirmation (even under auto / sessionAutoAllow).
	if effectiveRisk == RiskCritical {
		return SafetyDecision{
			Allowed:          true,
			RequiresApproval: true,
			EffectiveRisk:    RiskCritical,
			Reason:           "涉及高危命令或敏感系统路径，必须人工确认后执行",
		}
	}

	// 2. Always-ask policy requires confirmation for every tool call (unless user toggled session auto-allow).
	if policy == domain.HarnessApprovalAlwaysAsk {
		return SafetyDecision{
			Allowed:          true,
			RequiresApproval: !sessionAutoAllow,
			EffectiveRisk:    effectiveRisk,
		}
	}

	// 3. Auto policy allows non-critical operations directly.
	if policy == domain.HarnessApprovalAuto || sessionAutoAllow {
		return SafetyDecision{
			Allowed:          true,
			RequiresApproval: false,
			EffectiveRisk:    effectiveRisk,
		}
	}

	// 4. Default tiered policy (ask_writes): read-only tools auto-run; write/exec/gui require approval.
	needsApproval := effectiveRisk != RiskRead
	return SafetyDecision{
		Allowed:          true,
		RequiresApproval: needsApproval,
		EffectiveRisk:    effectiveRisk,
	}
}

// resolvePathReal resolves symlinks on p. For non-existent paths it resolves the longest
// existing ancestor and re-appends the remaining components, so symlinked parents cannot hide targets.
func resolvePathReal(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...)
		}
	}
}

func isSensitivePath(p string) bool {
	expanded := expandHomePath(p, "")
	clean := strings.ToLower(filepath.ToSlash(filepath.Clean(expanded)))
	resolved := strings.ToLower(filepath.ToSlash(resolvePathReal(expanded)))
	for _, marker := range sensitivePathMarkers {
		if strings.Contains(clean, marker) || strings.Contains(resolved, marker) {
			return true
		}
	}
	return false
}

// extractShellPathCandidates pulls path-like tokens (including those referencing qa_sandboxes) out of a shell command.
func extractShellPathCandidates(cmd string) []string {
	fields := strings.FieldsFunc(cmd, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '|', '&', '(', ')', '<', '>', '`':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		tok := strings.Trim(f, `"'`)
		if tok == "" {
			continue
		}
		if strings.Contains(tok, "=") && !strings.HasPrefix(tok, "/") && !strings.HasPrefix(tok, "~") && !strings.HasPrefix(tok, ".") {
			if idx := strings.IndexByte(tok, '='); idx >= 0 {
				tok = strings.Trim(tok[idx+1:], `"'`)
			}
		}
		if tok == "" {
			continue
		}
		if strings.Contains(tok, "qa_sandboxes") ||
			strings.HasPrefix(tok, "/") || strings.HasPrefix(tok, "~") ||
			strings.HasPrefix(tok, "./") || strings.HasPrefix(tok, "../") || strings.Contains(tok, "/../") {
			out = append(out, tok)
		}
	}
	return out
}

func checkSandboxIsolationViolation(toolName string, args map[string]any, sandboxDir string) string {
	cleanSandbox := resolvePathReal(expandHomePath(sandboxDir, ""))
	slashSandbox := filepath.ToSlash(cleanSandbox)
	idx := strings.Index(slashSandbox, "/qa_sandboxes/")
	if idx < 0 {
		return ""
	}
	sandboxesRoot := filepath.Clean(filepath.FromSlash(slashSandbox[:idx+len("/qa_sandboxes")]))

	checkPath := func(raw string, label string) string {
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		resolved := resolvePathReal(filepath.Clean(expandHomePath(raw, cleanSandbox)))
		if isPathWithin(resolved, sandboxesRoot) && !isPathWithin(resolved, cleanSandbox) {
			return "环境隔离护栏拦截：禁止跨专家沙箱访问或写入其他测试沙箱目录（" + label + "=" + resolved + "，当前专属沙箱=" + cleanSandbox + "）"
		}
		return ""
	}

	switch toolName {
	case "read_file", "write_file", "edit_file", "list_directory", "search_files":
		if p, _ := args["path"].(string); p != "" {
			return checkPath(p, "path")
		}
		if p, _ := args["directory"].(string); p != "" {
			return checkPath(p, "directory")
		}
	case "run_shell":
		if wd, _ := args["working_dir"].(string); wd != "" {
			if reason := checkPath(wd, "working_dir"); reason != "" {
				return reason
			}
		}
		if cmdStr, _ := args["command"].(string); cmdStr != "" {
			for _, tok := range extractShellPathCandidates(cmdStr) {
				if reason := checkPath(tok, "command"); reason != "" {
					return reason
				}
			}
		}
	}
	return ""
}

func isPathWithin(target, base string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

func checkToolScopeViolation(toolName string, args map[string]any, scope domain.ScopePolicy) string {
	switch toolName {
	case "run_shell":
		cmdStr, _ := args["command"].(string)
		for _, u := range domain.ExtractAllURLs(cmdStr) {
			if err := scope.ValidateURL(u); err != nil {
				return "Scope 白名单安全边界拦截（禁止测试未授权目标）：" + err.Error()
			}
		}
		for _, candidate := range extractBareNetworkTargets(cmdStr) {
			if err := scope.ValidateHost(candidate.host, candidate.hostPort); err != nil {
				return "Scope 白名单安全边界拦截（禁止对未授权主机发起网络操作）：" + err.Error()
			}
		}
	case "run_applescript":
		scriptStr, _ := args["script"].(string)
		for _, u := range domain.ExtractAllURLs(scriptStr) {
			if err := scope.ValidateURL(u); err != nil {
				return "Scope 白名单安全边界拦截：" + err.Error()
			}
		}
	case "a2a_conformance_check", "get_a2a_agent_card":
		if u, _ := args["endpoint_url"].(string); strings.TrimSpace(u) != "" {
			if err := scope.ValidateURL(u); err != nil {
				return "Scope 白名单安全边界拦截：" + err.Error()
			}
		}
	}
	return ""
}

type hostCandidate struct {
	host     string
	hostPort string
}

// extractBareNetworkTargets inspects segments invoking common CLI network utilities (curl, ping, nmap, nuclei, etc.)
// to catch bare domain or IPv4 targets that omit an explicit http:// scheme.
func extractBareNetworkTargets(cmd string) []hostCandidate {
	segments := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ';' || r == '|' || r == '&' || r == '\n'
	})
	var out []hostCandidate
	seen := map[string]bool{}

	for _, seg := range segments {
		tokens := strings.Fields(seg)
		if len(tokens) < 2 {
			continue
		}
		cmdIdx := 0
		for cmdIdx < len(tokens) && strings.Contains(tokens[cmdIdx], "=") && !strings.HasPrefix(tokens[cmdIdx], "-") {
			cmdIdx++
		}
		if cmdIdx >= len(tokens) {
			continue
		}
		bin := strings.ToLower(filepath.Base(tokens[cmdIdx]))
		if !networkCommandSet[bin] {
			continue
		}

		for i := cmdIdx + 1; i < len(tokens); i++ {
			tok := strings.Trim(tokens[i], `"'`+"`"+`,()`)
			if tok == "" || strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "$") || strings.Contains(tok, "://") {
				continue
			}
			// Skip explicit file path references
			if strings.HasPrefix(tok, "/") || strings.HasPrefix(tok, "./") || strings.HasPrefix(tok, "../") || strings.HasPrefix(tok, "~/") {
				continue
			}
			// Strip optional user@ prefix (e.g. ssh user@host)
			if at := strings.LastIndex(tok, "@"); at >= 0 && at+1 < len(tok) {
				tok = tok[at+1:]
			}
			// Strip optional /path suffix
			hostPort := tok
			if slash := strings.IndexByte(hostPort, '/'); slash >= 0 {
				hostPort = hostPort[:slash]
			}
			host := hostPort
			if h, _, err := net.SplitHostPort(hostPort); err == nil {
				host = h
			}
			host = strings.Trim(host, "[]")
			if host == "" {
				continue
			}

			// 1. Bare IP address (IPv4 or bracketed IPv6)
			if ip := net.ParseIP(host); ip != nil {
				if !seen[host] {
					seen[host] = true
					out = append(out, hostCandidate{host: host, hostPort: hostPort})
				}
				continue
			}

			// 2. Bare domain name (excluding common source/data file extensions)
			if bareHostPattern.MatchString(tok) {
				ext := strings.ToLower(filepath.Ext(host))
				if nonHostFileExtensions[ext] {
					continue
				}
				if !seen[host] {
					seen[host] = true
					out = append(out, hostCandidate{host: host, hostPort: hostPort})
				}
			}
		}
	}
	return out
}

// isJXAScript reports whether the run_applescript invocation uses JavaScript for Automation.
// An explicit language flag wins; otherwise common JXA markers (ObjC, Application(), $) are used
// to avoid mistaking AppleScript "do shell script" syntax for JXA's doShellScript().
func isJXAScript(language, script string) bool {
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang != "" {
		return lang == "javascript" || lang == "jxa"
	}
	lower := strings.ToLower(script)
	return strings.Contains(lower, "doshellscript") ||
		strings.Contains(lower, "objc.import") ||
		strings.Contains(script, "Application(") ||
		strings.Contains(script, "$.NSTask")
}
