package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
)

func skillsTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "load_skill",
			DisplayName: "加载全局 Skill",
			Group:       ToolGroupSkills,
			BaseRisk:    RiskRead,
			Description: "按需读取当前 Agent 已装备的全局 Skill 的完整 SKILL.md 指南，并列出其目录下的附属文件（references/、scripts/、examples/ 等）。",
			Params: map[string]*schema.ParameterInfo{
				"name": {
					Type:     schema.String,
					Desc:     "要加载的 Skill ID 或名称（必须位于当前 Agent 已装备的全局 Skills 清单中）",
					Required: true,
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if strings.TrimSpace(a.Name) == "" {
					return "加载全局 Skill"
				}
				return "加载 Skill: " + strings.TrimSpace(a.Name)
			},
			Execute: execLoadSkill,
		},
		{
			Name:        "read_skill_file",
			DisplayName: "读取 Skill 附属文件",
			Group:       ToolGroupSkills,
			BaseRisk:    RiskRead,
			Description: "只读获取已装备全局 Skill 目录内的附属文档或脚本（如 references/guide.md、scripts/check.py），支持可选行号范围。",
			Params: map[string]*schema.ParameterInfo{
				"name": {
					Type:     schema.String,
					Desc:     "Skill ID 或名称（必须位于当前 Agent 已装备的全局 Skills 清单中）",
					Required: true,
				},
				"path": {
					Type:     schema.String,
					Desc:     "相对于该 Skill 目录的文件路径（例如 references/checklist.md）",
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
					Name string `json:"name"`
					Path string `json:"path"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("读取 Skill 文件 %s:%s", strings.TrimSpace(a.Name), strings.TrimSpace(a.Path))
			},
			Execute: execReadSkillFile,
		},
	}
}

func execLoadSkill(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.Skills == nil {
		return &ToolResult{Output: "全局 Skills 服务未初始化", IsError: true}, nil
	}
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return &ToolResult{Output: "参数解析失败: " + err.Error(), IsError: true}, nil
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return &ToolResult{Output: "缺少必填参数 name", IsError: true}, nil
	}

	content, dirPath, files, err := execCtx.Skills.ReadSkill(ctx, execCtx.EnabledGlobalSkills, name)
	if err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Skill 目录: %s\n", dirPath))
	if len(files) > 0 {
		b.WriteString("目录内文件:\n")
		maxList := len(files)
		if maxList > 80 {
			maxList = 80
		}
		for _, f := range files[:maxList] {
			b.WriteString("- " + f + "\n")
		}
		if len(files) > maxList {
			b.WriteString(fmt.Sprintf("…（共 %d 个文件）\n", len(files)))
		}
	}
	b.WriteString("\n--- SKILL.md ---\n")
	b.WriteString(content)
	return &ToolResult{Output: b.String()}, nil
}

func execReadSkillFile(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.Skills == nil {
		return &ToolResult{Output: "全局 Skills 服务未初始化", IsError: true}, nil
	}
	var args struct {
		Name      string `json:"name"`
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return &ToolResult{Output: "参数解析失败: " + err.Error(), IsError: true}, nil
	}
	name := strings.TrimSpace(args.Name)
	relPath := strings.TrimSpace(args.Path)
	if name == "" || relPath == "" {
		return &ToolResult{Output: "缺少必填参数 name 或 path", IsError: true}, nil
	}

	out, err := execCtx.Skills.ReadSkillFile(ctx, execCtx.EnabledGlobalSkills, name, relPath, args.StartLine, args.EndLine)
	if err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: out}, nil
}
