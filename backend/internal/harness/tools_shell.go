package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

const (
	maxToolOutputBytes     = 24 * 1024
	shellCaptureLimitBytes = 64 * 1024
)

// cappedBuffer retains at most limit bytes (head + tail) while discarding the middle of
// high-volume command output, preventing unbounded memory growth.
type cappedBuffer struct {
	mu        sync.Mutex
	head      []byte
	tail      []byte
	total     int
	headLimit int
	tailLimit int
}

func newCappedBuffer(limit int) *cappedBuffer {
	if limit <= 0 {
		limit = shellCaptureLimitBytes
	}
	headLimit := limit * 2 / 3
	return &cappedBuffer{headLimit: headLimit, tailLimit: limit - headLimit}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	b.total += n
	if len(b.head) < b.headLimit {
		space := b.headLimit - len(b.head)
		take := n
		if take > space {
			take = space
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) > 0 {
		b.tail = append(b.tail, p...)
		if len(b.tail) > b.tailLimit {
			b.tail = b.tail[len(b.tail)-b.tailLimit:]
		}
	}
	return n, nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	head := trimInvalidUTF8Tail(string(b.head))
	tail := trimInvalidUTF8Head(string(b.tail))
	if b.total <= len(head)+len(tail) {
		return head + tail
	}
	omitted := b.total - len(head) - len(tail)
	return fmt.Sprintf("%s\n\n... [输出过长，已省略 %d 字节] ...\n\n%s", head, omitted, tail)
}

func trimInvalidUTF8Tail(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != utf8.RuneError || size > 1 {
			return s
		}
		s = s[:len(s)-1]
	}
	return s
}

func trimInvalidUTF8Head(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError || size > 1 {
			return s
		}
		s = s[1:]
	}
	return s
}

func isSensitiveEnvName(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if strings.HasPrefix(upper, "THINKTANK_") {
		return true
	}
	for _, marker := range []string{"SECRET", "TOKEN", "API_KEY", "APIKEY", "PASSWORD", "PASSWD", "PRIVATE_KEY", "CREDENTIAL", "ACCESS_KEY"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// sanitizedShellEnv returns the parent environment merged with the user's cached login/interactive
// shell environment (PATH, JAVA_HOME, DOCKER_HOST, etc.) and macOS tool fallbacks, with
// credentials/tokens stripped and explicit per-call extras applied on top.
func sanitizedShellEnv(extra map[string]string) []string {
	home, _ := os.UserHomeDir()
	guiLaunch := strings.TrimSpace(os.Getenv("THINKTANK_GUI_LAUNCH")) == "1"
	return buildSanitizedShellEnv(
		os.Environ(),
		getCachedUserShellEnv(),
		defaultToolFallbackDirs(home),
		guiLaunch,
		extra,
	)
}

func shellTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "run_shell",
			DisplayName: "终端命令",
			Group:       ToolGroupShell,
			BaseRisk:    RiskExec,
			Description: "在用户的 macOS 笔记本电脑上通过 zsh 执行命令行指令（如 git、python、brew、ls、ps、curl、构建脚本等），返回退出码和合并后的标准输出/错误输出。",
			Params: map[string]*schema.ParameterInfo{
				"command": {
					Type:     schema.String,
					Desc:     "要执行的完整 zsh 命令",
					Required: true,
				},
				"working_dir": {
					Type: schema.String,
					Desc: "可选，执行命令的工作目录（支持 ~，留空则使用 Agent 默认工作目录）",
				},
				"timeout_sec": {
					Type: schema.Integer,
					Desc: "可选，超时秒数（默认 60，最大 7200）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Command string `json:"command"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return truncateMiddle(strings.TrimSpace(a.Command), 120)
			},
			Execute: execRunShell,
		},
	}
}

func execRunShell(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Command    string `json:"command"`
		WorkingDir string `json:"working_dir"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	command := strings.TrimSpace(args.Command)
	if command == "" {
		return nil, errors.New("command 不能为空")
	}

	timeoutSec := args.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = execCtx.CommandTimeoutS
	}
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	if timeoutSec > domain.DefaultAgentWaitTimeoutSec {
		timeoutSec = domain.DefaultAgentWaitTimeoutSec
	}

	workDir := resolveWorkingDir(args.WorkingDir, execCtx.WorkingDir)

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	shellBin := "/bin/zsh"
	if _, err := os.Stat(shellBin); err != nil {
		shellBin = "/bin/sh"
	}

	// Run with "-c" for fast, side-effect-free execution; user login/interactive shell PATH
	// and tool variables (Docker, Homebrew, JAVA_HOME, etc.) are probed once and cached via
	// sanitizedShellEnv so macOS GUI launches see the same developer toolchain as Terminal.
	cmd := exec.Command(shellBin, "-c", command)
	cmd.Dir = workDir
	cmd.Env = sanitizedShellEnv(execCtx.EnvVars)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Bound how long Wait can block on inherited stdio pipes after the process is killed.
	cmd.WaitDelay = 2 * time.Second

	buf := newCappedBuffer(shellCaptureLimitBytes)
	cmd.Stdout = buf
	cmd.Stderr = buf

	if err := cmd.Start(); err != nil {
		return &ToolResult{Output: fmt.Sprintf("启动命令失败: %v", err), IsError: true}, nil
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	agentTimedOut := false
	canceled := false

	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			agentTimedOut = true
		} else if ctx.Err() != nil {
			canceled = true
		} else {
			timedOut = true
		}
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		waitErr = <-done
	}

	rawOut := truncateOutput(buf.String(), maxToolOutputBytes)
	if execCtx.OnHTTPStatus != nil {
		for _, code := range ExtractHTTPStatusesFromOutput(rawOut) {
			execCtx.OnHTTPStatus(code, "run_shell")
		}
	}
	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("cwd: %s\nexit_code: %d", workDir, exitCode))
	if agentTimedOut {
		sb.WriteString(" (达到 Agent 等待时间上限，已保留已输出内容)")
	} else if timedOut {
		sb.WriteString(fmt.Sprintf(" (超时 %ds 已强行中止)", timeoutSec))
	} else if canceled {
		sb.WriteString(" (用户已取消)")
	}
	sb.WriteString("\n")
	if strings.TrimSpace(rawOut) == "" {
		sb.WriteString("(无输出)")
	} else {
		sb.WriteString(rawOut)
	}

	return &ToolResult{
		Output:  sb.String(),
		IsError: exitCode != 0 || timedOut || agentTimedOut || canceled,
		Meta: map[string]any{
			"exit_code":       exitCode,
			"cwd":             workDir,
			"agent_timed_out": agentTimedOut,
		},
	}, nil
}

func resolveWorkingDir(override, defaultDir string) string {
	candidate := strings.TrimSpace(override)
	if candidate == "" {
		candidate = strings.TrimSpace(defaultDir)
	}
	if candidate == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
		return "/"
	}
	expanded := expandHomePath(candidate, defaultDir)
	if info, err := os.Stat(expanded); err == nil && info.IsDir() {
		return expanded
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "/"
}

func expandHomePath(p, baseDir string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return resolveWorkingDir("", baseDir)
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if trimmed == "~" {
				return home
			}
			return filepath.Join(home, trimmed[2:])
		}
	}
	if filepath.IsAbs(trimmed) {
		return filepath.Clean(trimmed)
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = home
		}
	} else if base == "~" || strings.HasPrefix(base, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if base == "~" {
				base = home
			} else {
				base = filepath.Join(home, base[2:])
			}
		}
	}
	return filepath.Clean(filepath.Join(base, trimmed))
}

func truncateOutput(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	headLen := maxBytes * 2 / 3
	tailLen := maxBytes / 3
	head := safeUTF8Head(s, headLen)
	tail := safeUTF8Tail(s, tailLen)
	return fmt.Sprintf("%s\n\n... [已省略 %d 字节] ...\n\n%s",
		head, len(s)-len(head)-len(tail), tail)
}

func safeUTF8Head(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if maxBytes >= len(s) {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func safeUTF8Tail(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if maxBytes >= len(s) {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func truncateMiddle(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
