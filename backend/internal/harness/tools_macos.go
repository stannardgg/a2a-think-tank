package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

func macosTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "system_info",
			DisplayName: "系统状态信息",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskRead,
			Description: "获取本机 macOS 系统版本、芯片架构、用户与工作目录、屏幕分辨率、磁盘与电池状态以及辅助功能/录屏权限状态。",
			Params:      nil,
			Summarize: func(string) string {
				return "读取本机 macOS 系统信息与权限状态"
			},
			Execute: execSystemInfo,
		},
		{
			Name:        "open_application",
			DisplayName: "打开应用/链接",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskExec,
			Description: "启动或激活指定的 macOS 应用（如 Safari、Finder、Notes、Terminal、Visual Studio Code），或用默认应用打开文件/网址。",
			Params: map[string]*schema.ParameterInfo{
				"app_name": {
					Type: schema.String,
					Desc: "macOS 应用名称（如 Safari、Notes、Calculator、Finder、Google Chrome）",
				},
				"target": {
					Type: schema.String,
					Desc: "可选，要打开的文件路径或 URL（如 https://example.com 或 ~/Desktop/report.pdf）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					AppName string `json:"app_name"`
					Target  string `json:"target"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.AppName != "" && a.Target != "" {
					return fmt.Sprintf("使用 %s 打开 %s", a.AppName, a.Target)
				}
				if a.AppName != "" {
					return "打开应用: " + a.AppName
				}
				return "打开目标: " + a.Target
			},
			Execute: execOpenApplication,
		},
		{
			Name:        "run_applescript",
			DisplayName: "执行 AppleScript",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskExec,
			Description: "通过 osascript 执行 AppleScript 或 JavaScript for Automation (JXA)，可自动化操控 Finder、Safari、Chrome、备忘录、日历、音乐、音量、深色模式等 macOS 原生能力。",
			Params: map[string]*schema.ParameterInfo{
				"script": {
					Type:     schema.String,
					Desc:     "要执行的 AppleScript 或 JXA 脚本内容",
					Required: true,
				},
				"language": {
					Type: schema.String,
					Desc: "可选，脚本语言：AppleScript（默认）或 JavaScript",
					Enum: []string{"AppleScript", "JavaScript"},
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Script   string `json:"script"`
					Language string `json:"language"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				lang := a.Language
				if lang == "" {
					lang = "AppleScript"
				}
				return fmt.Sprintf("[%s] %s", lang, truncateMiddle(strings.ReplaceAll(strings.TrimSpace(a.Script), "\n", " "), 100))
			},
			Execute: execRunAppleScript,
		},
		{
			Name:        "clipboard_get",
			DisplayName: "读取剪贴板",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskRead,
			Description: "读取当前 macOS 系统剪贴板中的文本内容。",
			Params:      nil,
			Summarize:   func(string) string { return "读取系统剪贴板" },
			Execute:     execClipboardGet,
		},
		{
			Name:        "clipboard_set",
			DisplayName: "写入剪贴板",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskWrite,
			Description: "将指定文本内容写入 macOS 系统剪贴板。",
			Params: map[string]*schema.ParameterInfo{
				"text": {
					Type:     schema.String,
					Desc:     "要复制到剪贴板的文本",
					Required: true,
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("写入剪贴板 (%d 字符)", len([]rune(a.Text)))
			},
			Execute: execClipboardSet,
		},
		{
			Name:        "send_notification",
			DisplayName: "发送系统通知",
			Group:       ToolGroupMacOS,
			BaseRisk:    RiskWrite,
			Description: "在 macOS 右上角弹出一条原生系统通知横幅。",
			Params: map[string]*schema.ParameterInfo{
				"title": {
					Type:     schema.String,
					Desc:     "通知标题",
					Required: true,
				},
				"message": {
					Type:     schema.String,
					Desc:     "通知正文",
					Required: true,
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Title   string `json:"title"`
					Message string `json:"message"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("%s: %s", a.Title, truncateMiddle(a.Message, 80))
			},
			Execute: execSendNotification,
		},
	}
}

func execSystemInfo(ctx context.Context, _ string, execCtx ExecContext) (*ToolResult, error) {
	hostname, _ := os.Hostname()
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	home, _ := os.UserHomeDir()
	perms := CheckMacPermissions()

	info := map[string]any{
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"hostname":      hostname,
		"user":          username,
		"home_dir":      home,
		"working_dir":   resolveWorkingDir("", execCtx.WorkingDir),
		"now":           time.Now().Format(time.RFC3339),
		"permissions":   perms,
		"macos_version": quickCmdOutput(ctx, "sw_vers", "-productVersion"),
		"macos_build":   quickCmdOutput(ctx, "sw_vers", "-buildVersion"),
		"uptime":        quickCmdOutput(ctx, "uptime"),
		"disk_root":     quickCmdOutput(ctx, "df", "-h", "/"),
		"battery":       quickCmdOutput(ctx, "pmset", "-g", "batt"),
		"frontmost_app": quickCmdOutput(ctx, "osascript", "-e", `tell application "System Events" to get name of first application process whose frontmost is true`),
	}
	b, _ := json.MarshalIndent(info, "", "  ")
	return &ToolResult{Output: string(b)}, nil
}

func execOpenApplication(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		AppName string `json:"app_name"`
		Target  string `json:"target"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	appName := strings.TrimSpace(args.AppName)
	target := strings.TrimSpace(args.Target)
	if appName == "" && target == "" {
		return nil, errors.New("app_name 和 target 不能同时为空")
	}

	cmdArgs := []string{}
	if appName != "" {
		cmdArgs = append(cmdArgs, "-a", appName)
	}
	if target != "" {
		if !strings.Contains(target, "://") {
			target = expandHomePath(target, execCtx.WorkingDir)
		}
		cmdArgs = append(cmdArgs, target)
	}

	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "/usr/bin/open", cmdArgs...).CombinedOutput()
	if err != nil {
		return &ToolResult{
			Output:  fmt.Sprintf("打开失败: %v\n%s", err, strings.TrimSpace(string(out))),
			IsError: true,
		}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已执行 open %s", strings.Join(cmdArgs, " "))}, nil
}

func execRunAppleScript(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Script   string `json:"script"`
		Language string `json:"language"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Script) == "" {
		return nil, errors.New("script 不能为空")
	}
	// Defense in depth: EvaluateSafety already blocks JXA doShellScript; re-check here in case the
	// executor is invoked directly.
	if isJXAScript(args.Language, args.Script) &&
		strings.Contains(strings.ReplaceAll(strings.ToLower(args.Script), " ", ""), "doshellscript") {
		return &ToolResult{Output: "已拦截：JXA 中禁止调用 doShellScript 执行 Shell 命令，请改用 run_shell 工具。", IsError: true}, nil
	}

	timeoutSec := execCtx.CommandTimeoutS
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if timeoutSec > domain.DefaultAgentWaitTimeoutSec {
		timeoutSec = domain.DefaultAgentWaitTimeoutSec
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmdArgs := []string{}
	if strings.EqualFold(args.Language, "JavaScript") || strings.EqualFold(args.Language, "JXA") {
		cmdArgs = append(cmdArgs, "-l", "JavaScript")
	}
	cmdArgs = append(cmdArgs, "-")

	cmd := exec.CommandContext(runCtx, "/usr/bin/osascript", cmdArgs...)
	cmd.Stdin = strings.NewReader(args.Script)
	out, err := cmd.CombinedOutput()
	trimmed := truncateOutput(strings.TrimSpace(string(out)), maxToolOutputBytes)
	if err != nil {
		return &ToolResult{
			Output:  fmt.Sprintf("AppleScript 执行失败: %v\n%s", err, trimmed),
			IsError: true,
		}, nil
	}
	if trimmed == "" {
		trimmed = "(执行成功，无返回文本)"
	}
	return &ToolResult{Output: trimmed}, nil
}

func execClipboardGet(ctx context.Context, _ string, _ ExecContext) (*ToolResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "/usr/bin/pbpaste").CombinedOutput()
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("读取剪贴板失败: %v", err), IsError: true}, nil
	}
	return &ToolResult{Output: truncateOutput(string(out), maxToolOutputBytes)}, nil
}

func execClipboardSet(ctx context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "/usr/bin/pbcopy")
	cmd.Stdin = bytes.NewBufferString(args.Text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return &ToolResult{Output: fmt.Sprintf("写入剪贴板失败: %v %s", err, string(out)), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已将 %d 字符写入剪贴板", len([]rune(args.Text)))}, nil
}

func execSendNotification(ctx context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	title := escapeAppleScriptString(args.Title)
	msg := escapeAppleScriptString(args.Message)
	script := fmt.Sprintf(`display notification "%s" with title "%s"`, msg, title)
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(runCtx, "/usr/bin/osascript", "-e", script).CombinedOutput(); err != nil {
		return &ToolResult{Output: fmt.Sprintf("发送通知失败: %v %s", err, string(out)), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已发送系统通知：%s - %s", args.Title, args.Message)}, nil
}

func escapeAppleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func quickCmdOutput(ctx context.Context, name string, args ...string) string {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
