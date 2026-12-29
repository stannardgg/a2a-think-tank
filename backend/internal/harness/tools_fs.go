package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cloudwego/eino/schema"
)

func filesystemTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "read_file",
			DisplayName: "读取文件",
			Group:       ToolGroupFilesystem,
			BaseRisk:    RiskRead,
			Description: "读取本机文本文件内容，支持指定起始行与结束行（1-indexed）。路径支持 ~ 和相对工作目录路径。",
			Params: map[string]*schema.ParameterInfo{
				"path": {
					Type:     schema.String,
					Desc:     "文件路径（绝对路径、~ 开头或相对工作目录）",
					Required: true,
				},
				"start_line": {
					Type: schema.Integer,
					Desc: "可选，起始行号（从 1 开始）",
				},
				"end_line": {
					Type: schema.Integer,
					Desc: "可选，结束行号（包含）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return a.Path
			},
			Execute: execReadFile,
		},
		{
			Name:        "write_file",
			DisplayName: "写入文件",
			Group:       ToolGroupFilesystem,
			BaseRisk:    RiskWrite,
			Description: "创建新文件或覆写已有文件内容，自动创建缺失的父目录。",
			Params: map[string]*schema.ParameterInfo{
				"path": {
					Type:     schema.String,
					Desc:     "目标文件路径",
					Required: true,
				},
				"content": {
					Type:     schema.String,
					Desc:     "要写入的完整文本内容",
					Required: true,
				},
				"append": {
					Type: schema.Boolean,
					Desc: "可选，为 true 时追加到文件末尾而非覆写",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Path    string `json:"path"`
					Content string `json:"content"`
					Append  bool   `json:"append"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				mode := "写入"
				if a.Append {
					mode = "追加"
				}
				return fmt.Sprintf("%s %s (%d 字节)", mode, a.Path, len(a.Content))
			},
			Execute: execWriteFile,
		},
		{
			Name:        "edit_file",
			DisplayName: "编辑文件",
			Group:       ToolGroupFilesystem,
			BaseRisk:    RiskWrite,
			Description: "对已有文件进行精确文本查找替换（将 old_text 替换为 new_text）。",
			Params: map[string]*schema.ParameterInfo{
				"path": {
					Type:     schema.String,
					Desc:     "目标文件路径",
					Required: true,
				},
				"old_text": {
					Type:     schema.String,
					Desc:     "文件中待替换的原文本（必须精确匹配）",
					Required: true,
				},
				"new_text": {
					Type:     schema.String,
					Desc:     "替换后的新文本",
					Required: true,
				},
				"replace_all": {
					Type: schema.Boolean,
					Desc: "可选，是否替换全部匹配项（默认仅替换第一处，若有多处匹配则提示）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return "编辑 " + a.Path
			},
			Execute: execEditFile,
		},
		{
			Name:        "list_directory",
			DisplayName: "列出目录",
			Group:       ToolGroupFilesystem,
			BaseRisk:    RiskRead,
			Description: "列出指定目录下的文件和子目录信息（名称、类型、大小、修改时间）。",
			Params: map[string]*schema.ParameterInfo{
				"path": {
					Type: schema.String,
					Desc: "目录路径（留空则使用默认工作目录）",
				},
				"max_depth": {
					Type: schema.Integer,
					Desc: "可选，递归深度（1-3，默认 1）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.Path == "" {
					return "列出默认工作目录"
				}
				return a.Path
			},
			Execute: execListDirectory,
		},
		{
			Name:        "search_files",
			DisplayName: "搜索文件",
			Group:       ToolGroupFilesystem,
			BaseRisk:    RiskRead,
			Description: "在指定目录下按文件名通配符（glob）或文本内容关键词（query）搜索本地文件。",
			Params: map[string]*schema.ParameterInfo{
				"path": {
					Type: schema.String,
					Desc: "搜索根目录（留空则使用默认工作目录）",
				},
				"glob": {
					Type: schema.String,
					Desc: "可选，文件名通配符（如 *.go, *.md, *report*）",
				},
				"query": {
					Type: schema.String,
					Desc: "可选，按文件内容不区分大小写检索的关键词",
				},
				"max_results": {
					Type: schema.Integer,
					Desc: "可选，最大返回结果数（默认 40，上限 100）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Path  string `json:"path"`
					Glob  string `json:"glob"`
					Query string `json:"query"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				parts := []string{}
				if a.Path != "" {
					parts = append(parts, a.Path)
				}
				if a.Glob != "" {
					parts = append(parts, "glob="+a.Glob)
				}
				if a.Query != "" {
					parts = append(parts, "query="+a.Query)
				}
				return strings.Join(parts, " · ")
			},
			Execute: execSearchFiles,
		},
	}
}

func execReadFile(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return nil, errors.New("path 不能为空")
	}
	target := expandHomePath(args.Path, execCtx.WorkingDir)

	info, err := os.Stat(target)
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("无法访问文件 %s: %v", target, err), IsError: true}, nil
	}
	if info.IsDir() {
		return &ToolResult{Output: fmt.Sprintf("%s 是一个目录，请改用 list_directory", target), IsError: true}, nil
	}
	if info.Size() > 5*1024*1024 {
		return &ToolResult{Output: fmt.Sprintf("文件过大 (%d 字节)，请使用 run_shell 的 head/tail/sed 读取片段", info.Size()), IsError: true}, nil
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("读取文件失败: %v", err), IsError: true}, nil
	}
	// Detect likely binary content
	probe := raw
	if len(probe) > 800 {
		probe = probe[:800]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return &ToolResult{Output: fmt.Sprintf("文件 %s 似乎是二进制文件 (%d 字节)，无法直接按文本展示", target, len(raw)), IsError: true}, nil
	}

	lines := strings.Split(string(raw), "\n")
	total := len(lines)
	start := args.StartLine
	if start < 1 {
		start = 1
	}
	end := args.EndLine
	if end <= 0 || end > total {
		end = total
	}
	if start > total {
		return &ToolResult{Output: fmt.Sprintf("文件 %s 共 %d 行，start_line=%d 超出范围", target, total, start)}, nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("File: %s (lines %d-%d of %d)\n", target, start, end, total))
	for i := start; i <= end; i++ {
		b.WriteString(fmt.Sprintf("%4d | %s\n", i, lines[i-1]))
		if b.Len() > maxToolOutputBytes {
			b.WriteString(fmt.Sprintf("... [内容超过 %d 字节已截断，请指定 start_line/end_line 分段读取]", maxToolOutputBytes))
			break
		}
	}
	return &ToolResult{Output: b.String()}, nil
}

func execWriteFile(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Append  bool   `json:"append"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return nil, errors.New("path 不能为空")
	}
	target := expandHomePath(args.Path, execCtx.WorkingDir)

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return &ToolResult{Output: fmt.Sprintf("创建目录失败: %v", err), IsError: true}, nil
	}

	if args.Append {
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return &ToolResult{Output: fmt.Sprintf("打开文件失败: %v", err), IsError: true}, nil
		}
		_, wErr := f.WriteString(args.Content)
		cErr := f.Close()
		if wErr != nil || cErr != nil {
			return &ToolResult{Output: fmt.Sprintf("追加写入失败: %v %v", wErr, cErr), IsError: true}, nil
		}
		return &ToolResult{Output: fmt.Sprintf("已追加写入 %d 字节到 %s", len(args.Content), target)}, nil
	}

	if err := os.WriteFile(target, []byte(args.Content), 0o644); err != nil {
		return &ToolResult{Output: fmt.Sprintf("写入文件失败: %v", err), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已写入 %d 字节到 %s", len(args.Content), target)}, nil
}

func execEditFile(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Path       string `json:"path"`
		OldText    string `json:"old_text"`
		NewText    string `json:"new_text"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" || args.OldText == "" {
		return nil, errors.New("path 和 old_text 不能为空")
	}
	target := expandHomePath(args.Path, execCtx.WorkingDir)

	raw, err := os.ReadFile(target)
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("读取文件失败: %v", err), IsError: true}, nil
	}
	content := string(raw)
	count := strings.Count(content, args.OldText)
	if count == 0 {
		return &ToolResult{Output: fmt.Sprintf("未在 %s 中找到匹配的 old_text", target), IsError: true}, nil
	}
	if count > 1 && !args.ReplaceAll {
		return &ToolResult{Output: fmt.Sprintf("在 %s 中找到 %d 处匹配，请提供更多上下文使其唯一，或设置 replace_all=true", target, count), IsError: true}, nil
	}

	var updated string
	if args.ReplaceAll {
		updated = strings.ReplaceAll(content, args.OldText, args.NewText)
	} else {
		updated = strings.Replace(content, args.OldText, args.NewText, 1)
	}
	if err := os.WriteFile(target, []byte(updated), 0o644); err != nil {
		return &ToolResult{Output: fmt.Sprintf("写回文件失败: %v", err), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("成功编辑 %s（替换了 %d 处）", target, count)}, nil
}

func execListDirectory(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Path     string `json:"path"`
		MaxDepth int    `json:"max_depth"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	maxDepth := args.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 1
	}
	if maxDepth > 3 {
		maxDepth = 3
	}

	root := expandHomePath(args.Path, execCtx.WorkingDir)
	info, err := os.Stat(root)
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("无法访问目录 %s: %v", root, err), IsError: true}, nil
	}
	if !info.IsDir() {
		return &ToolResult{Output: fmt.Sprintf("%s 不是目录", root), IsError: true}, nil
	}

	var lines []string
	var walk func(dir string, depth int, prefix string)
	walk = func(dir string, depth int, prefix string) {
		if len(lines) >= 200 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			lines = append(lines, fmt.Sprintf("%s[error: %v]", prefix, err))
			return
		}
		sort.Slice(entries, func(i, j int) bool {
			di, dj := entries[i].IsDir(), entries[j].IsDir()
			if di != dj {
				return di
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if len(lines) >= 200 {
				return
			}
			name := e.Name()
			if e.IsDir() {
				lines = append(lines, fmt.Sprintf("%s[DIR]  %s/", prefix, name))
				if depth < maxDepth && name != ".git" && name != "node_modules" && name != ".build" {
					walk(filepath.Join(dir, name), depth+1, prefix+"  ")
				}
			} else {
				var size int64
				if fi, err := e.Info(); err == nil {
					size = fi.Size()
				}
				lines = append(lines, fmt.Sprintf("%s[FILE] %s (%d B)", prefix, name, size))
			}
		}
	}

	walk(root, 1, "")
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Directory: %s (%d entries shown)\n", root, len(lines)))
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	if len(lines) >= 200 {
		b.WriteString("... [条目超过 200 个已截断]")
	}
	return &ToolResult{Output: b.String()}, nil
}

func execSearchFiles(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Path       string `json:"path"`
		Glob       string `json:"glob"`
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	maxRes := args.MaxResults
	if maxRes <= 0 {
		maxRes = 40
	}
	if maxRes > 100 {
		maxRes = 100
	}
	root := expandHomePath(args.Path, execCtx.WorkingDir)
	queryLower := strings.ToLower(strings.TrimSpace(args.Query))
	globPat := strings.TrimSpace(args.Glob)

	var matches []string
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, ".build": true, ".venv": true,
		"venv": true, "DerivedData": true,
	}
	homeLibrary := ""
	if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
		homeLibrary = filepath.Clean(filepath.Join(home, "Library"))
	}
	// Reuse one scanner buffer for every file instead of allocating 64KB per candidate.
	scanBuf := make([]byte, 64*1024, 256*1024)

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			// Never descend into ~/Library (caches, application support, logs) when scanning the home tree.
			if homeLibrary != "" && filepath.Clean(p) == homeLibrary {
				return filepath.SkipDir
			}
			return nil
		}
		if len(matches) >= maxRes {
			return filepath.SkipAll
		}

		if globPat != "" {
			ok, _ := filepath.Match(globPat, d.Name())
			if !ok {
				return nil
			}
		}

		if queryLower == "" {
			matches = append(matches, p)
			return nil
		}

		fi, err := d.Info()
		if err != nil || fi.Size() > 1024*1024 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}

		scanner := bufio.NewScanner(f)
		scanner.Buffer(scanBuf[:0], 256*1024)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if strings.Contains(strings.ToLower(line), queryLower) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", p, lineNum, truncateMiddle(strings.TrimSpace(line), 140)))
				if len(matches) >= maxRes {
					_ = f.Close()
					return filepath.SkipAll
				}
			}
		}
		// Close per file rather than deferring inside the walk callback (defers would accumulate
		// one open file descriptor per visited file until the whole walk finishes).
		_ = f.Close()
		return nil
	})
	if err != nil && !errors.Is(err, filepath.SkipAll) && !errors.Is(err, context.Canceled) {
		return &ToolResult{Output: fmt.Sprintf("搜索失败: %v", err), IsError: true}, nil
	}

	if len(matches) == 0 {
		return &ToolResult{Output: fmt.Sprintf("在 %s 中未找到匹配结果", root)}, nil
	}
	return &ToolResult{
		Output: fmt.Sprintf("在 %s 找到 %d 条结果:\n%s", root, len(matches), strings.Join(matches, "\n")),
	}, nil
}
