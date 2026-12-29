package domain

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ScopePolicy restricts testing targets to explicitly authorized domains and CIDR IP ranges.
type ScopePolicy struct {
	EnforceScope   bool     `json:"enforce_scope"`
	AllowedDomains []string `json:"allowed_domains"` // e.g. ["localhost", "127.0.0.1", "*.staging.local"]
	AllowedCIDRs   []string `json:"allowed_cidrs"`   // e.g. ["127.0.0.0/8", "::1/128", "10.0.0.0/8"]
}

// CircuitBreakerConfig configures automatic target health monitoring and emergency A2A Task Cancel.
type CircuitBreakerConfig struct {
	Enabled          bool    `json:"enabled"`
	Max5xxRate       float64 `json:"max_5xx_rate"`       // 0.0 - 1.0 (default 0.20 = 20%)
	MinSamples       int     `json:"min_samples"`        // Minimum responses before rate trips (default 5)
	Max5xxCount      int     `json:"max_5xx_count"`      // Hard cap on 5xx errors before immediate trip (default 5)
	ProbeIntervalSec int     `json:"probe_interval_sec"` // Active health probe cadence in seconds (default 3)
	ProbeTimeoutSec  int     `json:"probe_timeout_sec"`  // Per-probe HTTP timeout in seconds (default 3)
	ProbePath        string  `json:"probe_path"`         // Optional relative path, e.g. "/health"
}

// QAGuardrailPolicy stores orchestrator-level isolation, evidence-chain, scope, and circuit-breaker rules.
type QAGuardrailPolicy struct {
	StagedExecution        bool                 `json:"staged_execution"`         // Enforce Stage 1 -> Stage 2 -> Stage 3 ordering
	IsolateHeavySequential bool                 `json:"isolate_heavy_sequential"` // Run Stage 3 intrusive/load specialists sequentially
	RequireEvidenceChain   bool                 `json:"require_evidence_chain"`   // Enforce deterministic evidence verification
	TenantPool             []string             `json:"tenant_pool"`              // Optional pre-defined tenant/account IDs
	Scope                  ScopePolicy          `json:"scope"`
	CircuitBreaker         CircuitBreakerConfig `json:"circuit_breaker"`
}

// DefaultQAGuardrailPolicy returns safe local-first defaults with strict scope, staging, evidence gate, and 5xx breaker.
func DefaultQAGuardrailPolicy() QAGuardrailPolicy {
	return QAGuardrailPolicy{
		StagedExecution:        true,
		IsolateHeavySequential: true,
		RequireEvidenceChain:   true,
		TenantPool:             []string{"qa-tenant-alpha", "qa-tenant-beta", "qa-tenant-gamma", "qa-tenant-delta"},
		Scope: ScopePolicy{
			EnforceScope:   true,
			AllowedDomains: []string{"localhost", "127.0.0.1", "*.local", "*.test"},
			AllowedCIDRs:   []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"},
		},
		CircuitBreaker: CircuitBreakerConfig{
			Enabled:          true,
			Max5xxRate:       0.20,
			MinSamples:       5,
			Max5xxCount:      5,
			ProbeIntervalSec: 3,
			ProbeTimeoutSec:  3,
			ProbePath:        "",
		},
	}
}

// Normalize clamps bounds and populates sensible defaults on a QAGuardrailPolicy.
func (p QAGuardrailPolicy) Normalize() QAGuardrailPolicy {
	out := p
	if out.CircuitBreaker.Max5xxRate <= 0 || out.CircuitBreaker.Max5xxRate > 1 {
		out.CircuitBreaker.Max5xxRate = 0.20
	}
	if out.CircuitBreaker.MinSamples < 1 {
		out.CircuitBreaker.MinSamples = 5
	}
	if out.CircuitBreaker.Max5xxCount < 1 {
		out.CircuitBreaker.Max5xxCount = 5
	}
	if out.CircuitBreaker.ProbeIntervalSec < 1 {
		out.CircuitBreaker.ProbeIntervalSec = 3
	}
	if out.CircuitBreaker.ProbeIntervalSec > 60 {
		out.CircuitBreaker.ProbeIntervalSec = 60
	}
	if out.CircuitBreaker.ProbeTimeoutSec < 1 {
		out.CircuitBreaker.ProbeTimeoutSec = 3
	}
	if out.CircuitBreaker.ProbeTimeoutSec > 30 {
		out.CircuitBreaker.ProbeTimeoutSec = 30
	}
	out.Scope.AllowedDomains = cleanStringList(out.Scope.AllowedDomains)
	out.Scope.AllowedCIDRs = cleanStringList(out.Scope.AllowedCIDRs)
	out.TenantPool = cleanStringList(out.TenantPool)
	return out
}

// ValidateURL verifies that rawURL is a valid http/https/ws/wss URL whose host/IP is permitted by ScopePolicy.
func (s ScopePolicy) ValidateURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return NewValidationError("无效的目标 URL %q: %v", trimmed, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
		return NewValidationError("不支持的协议 %q（仅允许 http/https/ws/wss）", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return NewValidationError("目标 URL %q 缺少主机名", trimmed)
	}
	if !s.EnforceScope {
		return nil
	}
	return s.ValidateHost(host, u.Host)
}

// CheckResolvedIP validates a DNS-resolved address against the scope policy.
// It is intended to be called from http.Transport.DialContext so DNS rebinding cannot bypass the whitelist.
func (s ScopePolicy) CheckResolvedIP(ip net.IP) error {
	if ip == nil {
		return NewValidationError("无法解析目标 IP")
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return NewValidationError("目标解析地址 %s 属于禁止访问的保留网段", ip.String())
	}
	if !s.EnforceScope || len(s.AllowedCIDRs) == 0 {
		return nil
	}
	for _, rawCIDR := range s.AllowedCIDRs {
		c := strings.TrimSpace(rawCIDR)
		if c == "" {
			continue
		}
		if strings.Contains(c, "/") {
			if _, ipNet, err := net.ParseCIDR(c); err == nil && ipNet.Contains(ip) {
				return nil
			}
		} else if allowedIP := net.ParseIP(c); allowedIP != nil && allowedIP.Equal(ip) {
			return nil
		}
	}
	return NewValidationError("目标解析地址 %s 不在 Scope 允许的 IP 网段内（允许网段: %v）", ip.String(), s.AllowedCIDRs)
}

// ValidateURLWithDNS performs string-level validation first, then resolves the hostname and verifies
// every resolved address against AllowedCIDRs (best-effort: unresolvable hosts defer enforcement to DialContext).
func (s ScopePolicy) ValidateURLWithDNS(ctx context.Context, rawURL string) error {
	if err := s.ValidateURL(rawURL); err != nil {
		return err
	}
	if !s.EnforceScope {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		return s.CheckResolvedIP(ip)
	}
	if len(s.AllowedCIDRs) == 0 {
		return nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if err != nil || len(ips) == 0 {
		return nil
	}
	for _, ip := range ips {
		if err := s.CheckResolvedIP(ip.IP); err == nil {
			return nil
		}
	}
	return NewValidationError("目标主机 %q 解析后的 IP 均不在 Scope 允许网段内（允许网段: %v）", host, s.AllowedCIDRs)
}

// ValidateHost checks a hostname or IP address against AllowedDomains and AllowedCIDRs.
func (s ScopePolicy) ValidateHost(hostname, hostPort string) error {
	if !s.EnforceScope {
		return nil
	}
	if len(s.AllowedDomains) == 0 && len(s.AllowedCIDRs) == 0 {
		return NewValidationError("Scope 白名单已启用但未配置任何允许的域名或 IP 段，已拒绝访问 %q", hostname)
	}

	h := strings.ToLower(strings.TrimSpace(hostname))
	hp := strings.ToLower(strings.TrimSpace(hostPort))

	// 1. Check domain / host patterns
	for _, rawPattern := range s.AllowedDomains {
		pat := strings.ToLower(strings.TrimSpace(rawPattern))
		if pat == "" {
			continue
		}
		if pat == "*" || pat == h || (hp != "" && pat == hp) {
			return nil
		}
		if strings.HasPrefix(pat, "*.") {
			suffix := pat[1:] // ".example.com"
			bare := pat[2:]   // "example.com"
			if h == bare || strings.HasSuffix(h, suffix) {
				return nil
			}
		}
	}

	// 2. Check IP / CIDR ranges
	if ip := net.ParseIP(h); ip != nil {
		for _, rawCIDR := range s.AllowedCIDRs {
			c := strings.TrimSpace(rawCIDR)
			if c == "" {
				continue
			}
			if strings.Contains(c, "/") {
				if _, ipNet, err := net.ParseCIDR(c); err == nil && ipNet.Contains(ip) {
					return nil
				}
			} else if allowedIP := net.ParseIP(c); allowedIP != nil && allowedIP.Equal(ip) {
				return nil
			}
		}
	}

	return NewValidationError("目标主机 %q 不在 Scope 白名单内（允许域名: %v，允许网段: %v）", hostname, s.AllowedDomains, s.AllowedCIDRs)
}

// urlExtractPattern restricts matches to printable ASCII URL characters so trailing prose or
// CJK punctuation (e.g. "（", "。") can never bleed into an extracted URL.
var urlExtractPattern = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)

// ExtractAllURLs returns every http/https/ws/wss URL embedded inside a shell command or prompt.
// Intended for security scanning of executable commands/scripts where any URL may be contacted.
func ExtractAllURLs(text string) []string {
	matches := urlExtractPattern.FindAllString(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		cleaned := strings.TrimRight(m, ".,:;!?'\")")
		if parsesAsAbsoluteURL(cleaned) && !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	return out
}

// ExtractURLsFromText returns actionable target URLs (IP literals, localhost, or URLs with an
// explicit non-default port) mentioned in task prose. Plain documentation links such as
// "https://example.org/spec" are ignored so they are not misread as QA targets.
func ExtractURLsFromText(text string) []string {
	all := ExtractAllURLs(text)
	if len(all) == 0 {
		return nil
	}
	out := make([]string, 0, len(all))
	for _, raw := range all {
		if isTargetLikeURL(raw) {
			out = append(out, raw)
		}
	}
	return out
}

func parsesAsAbsoluteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ws" || u.Scheme == "wss") && u.Host != ""
}

// isTargetLikeURL reports whether raw looks like a concrete network target rather than a prose link.
func isTargetLikeURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "::1" || net.ParseIP(host) != nil {
		return true
	}
	if port := u.Port(); port != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "ws":
			return port != "80"
		case "https", "wss":
			return port != "443"
		}
		return true
	}
	return false
}

// QAStageKind categorizes execution isolation phases.
type QAStageKind string

const (
	QAStageAnalysis       QAStageKind = "analysis"        // Stage 1: Git diff / AST / Card baseline (read-only)
	QAStageReadonlyLight  QAStageKind = "readonly_light"  // Stage 2: UI crawl / Functional & contract checks (parallel, low-impact)
	QAStageIntrusiveHeavy QAStageKind = "intrusive_heavy" // Stage 3: Security scan / Load & chaos testing (isolated/sequential)
)

// TestContext carries per-agent isolation boundaries, tenant identity, sandbox path, and scope rules across A2A.
type TestContext struct {
	RunID                string      `json:"run_id"`
	StageName            string      `json:"stage_name"`
	StageKind            QAStageKind `json:"stage_kind"`
	TargetURL            string      `json:"target_url,omitempty"`
	TenantID             string      `json:"tenant_id"`
	AccountID            string      `json:"account_id"`
	DataPrefix           string      `json:"data_prefix"`
	SandboxDir           string      `json:"sandbox_dir"`
	ScopePolicy          ScopePolicy `json:"scope_policy"`
	RequireEvidenceChain bool        `json:"require_evidence_chain"`
}

// EnvMap formats this TestContext as shell environment variables injected into specialist subprocesses.
func (tc *TestContext) EnvMap() map[string]string {
	if tc == nil {
		return nil
	}
	return map[string]string{
		"QA_RUN_ID":        tc.RunID,
		"QA_STAGE_NAME":    tc.StageName,
		"QA_STAGE_KIND":    string(tc.StageKind),
		"QA_TARGET_URL":    tc.TargetURL,
		"QA_TENANT_ID":     tc.TenantID,
		"QA_ACCOUNT_ID":    tc.AccountID,
		"QA_DATA_PREFIX":   tc.DataPrefix,
		"QA_SANDBOX_DIR":   tc.SandboxDir,
		"QA_ALLOWED_SCOPE": strings.Join(append(append([]string{}, tc.ScopePolicy.AllowedDomains...), tc.ScopePolicy.AllowedCIDRs...), ","),
	}
}

// FindingClassification is assigned deterministically by the evidence verifier (never blindly trusted from LLM).
type FindingClassification string

const (
	FindingConfirmedDefect FindingClassification = "confirmed_defect" // 确认缺陷
	FindingSuspectedAlert  FindingClassification = "suspected_alert"  // 疑似告警
)

// EvidenceType classifies reproducible artifacts attached to a bug report.
type EvidenceType string

const (
	EvidenceHTTPExchange    EvidenceType = "http_exchange"
	EvidencePlaywrightTrace EvidenceType = "playwright_trace"
	EvidenceReproScript     EvidenceType = "repro_script"
	EvidenceToolOutput      EvidenceType = "tool_output"
	EvidenceDiffRef         EvidenceType = "diff_ref"
	EvidenceConformanceRaw  EvidenceType = "conformance_raw"
)

// EvidenceItem captures concrete reproducible proof backing a reported finding.
type EvidenceItem struct {
	Type            EvidenceType `json:"type"`
	Title           string       `json:"title,omitempty"`
	ArtifactPath    string       `json:"artifact_path,omitempty"`
	ToolExecutionID string       `json:"tool_execution_id,omitempty"`
	HTTPRequest     string       `json:"http_request,omitempty"`
	HTTPResponse    string       `json:"http_response,omitempty"`
	ReproScript     string       `json:"repro_script,omitempty"`
	ConsoleErrors   []string     `json:"console_errors,omitempty"`
	DOMSnapshot     string       `json:"dom_snapshot,omitempty"`
	Verified        bool         `json:"verified"`
	VerifyNote      string       `json:"verify_note,omitempty"`
}

// QAFinding represents a structured issue emitted inside an A2A Artifact with deterministic evidence verification.
type QAFinding struct {
	ID              string                `json:"id"`
	RunID           string                `json:"run_id,omitempty"`
	AgentID         string                `json:"agent_id,omitempty"`
	AgentName       string                `json:"agent_name,omitempty"`
	Stage           string                `json:"stage,omitempty"`
	Skill           string                `json:"skill,omitempty"`
	Title           string                `json:"title"`
	Severity        string                `json:"severity"` // P0 | P1 | P2 | P3
	Description     string                `json:"description"`
	Classification  FindingClassification `json:"classification"`
	Evidence        []EvidenceItem        `json:"evidence"`
	DowngradeReason string                `json:"downgrade_reason,omitempty"`
	Recommendation  string                `json:"recommendation,omitempty"`
	CreatedAt       time.Time             `json:"created_at"`
}

// CircuitBreakerState records live 5xx telemetry and trip details for a QA run.
type CircuitBreakerState struct {
	Enabled            bool       `json:"enabled"`
	Tripped            bool       `json:"tripped"`
	TrippedAt          *time.Time `json:"tripped_at,omitempty"`
	Reason             string     `json:"reason,omitempty"`
	ObservedTotal      int        `json:"observed_total"`
	Observed5xx        int        `json:"observed_5xx"`
	Observed5xxRate    float64    `json:"observed_5xx_rate"`
	Max5xxRate         float64    `json:"max_5xx_rate"`
	Max5xxCount        int        `json:"max_5xx_count"`
	CanceledTasksCount int        `json:"canceled_tasks_count"`
}

// QAStageTaskResult captures one specialist execution within a stage along with its isolated TestContext.
type QAStageTaskResult struct {
	AgentID        string       `json:"agent_id"`
	AgentName      string       `json:"agent_name"`
	Skill          string       `json:"skill,omitempty"`
	TaskID         string       `json:"task_id,omitempty"`
	Status         string       `json:"status"` // completed | failed | canceled | skipped_circuit_breaker | blocked_scope
	DurationMS     int64        `json:"duration_ms"`
	Error          string       `json:"error,omitempty"`
	Response       string       `json:"response,omitempty"`
	TestContext    *TestContext `json:"test_context,omitempty"`
	ConfirmedCount int          `json:"confirmed_count"`
	SuspectedCount int          `json:"suspected_count"`
}

// QAStageSummary captures execution progress and results for a single stage.
type QAStageSummary struct {
	StageIndex int                 `json:"stage_index"`
	Name       string              `json:"name"`
	Kind       QAStageKind         `json:"kind"`
	Mode       string              `json:"mode"`   // parallel | sequential
	Status     string              `json:"status"` // pending | running | completed | partial_failed | aborted_circuit_breaker | canceled
	DurationMS int64               `json:"duration_ms"`
	Tasks      []QAStageTaskResult `json:"tasks"`
}

// QARunRecord persists an orchestrated QA run (stages, tenant sandboxes, findings, circuit breaker) in SQLite.
type QARunRecord struct {
	ID                 string              `gorm:"primaryKey;type:text" json:"id"`
	ConversationID     string              `gorm:"type:text;index" json:"conversation_id"`
	TargetURL          string              `gorm:"type:text" json:"target_url"`
	Status             string              `gorm:"type:text;index" json:"status"` // running | completed | aborted_circuit_breaker | blocked_scope | canceled | failed
	Summary            string              `gorm:"type:text" json:"summary"`
	ScopeJSON          string              `gorm:"type:text" json:"-"`
	Scope              ScopePolicy         `gorm:"-" json:"scope"`
	CircuitBreakerJSON string              `gorm:"type:text" json:"-"`
	CircuitBreaker     CircuitBreakerState `gorm:"-" json:"circuit_breaker"`
	StagesJSON         string              `gorm:"type:text" json:"-"`
	Stages             []QAStageSummary    `gorm:"-" json:"stages"`
	FindingsJSON       string              `gorm:"type:text" json:"-"`
	Findings           []QAFinding         `gorm:"-" json:"findings"`
	ConfirmedDefects   int                 `json:"confirmed_defects"`
	SuspectedAlerts    int                 `json:"suspected_alerts"`
	StartedAt          time.Time           `gorm:"index" json:"started_at"`
	FinishedAt         *time.Time          `json:"finished_at,omitempty"`
}

func cleanStringList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
