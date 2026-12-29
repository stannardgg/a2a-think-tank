package harness

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

func maintenanceTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "inspect_sandbox_cache",
			DisplayName: "巡检沙箱缓存占用",
			Group:       ToolGroupMaintenance,
			BaseRisk:    RiskRead,
			Description: "扫描 QA 专家沙箱目录 (qa_sandboxes)、临时沙箱缓存目录以及孤儿上传残片与未绑定附件的磁盘占用统计，并返回受保护的在途运行信息。",
			Params:      map[string]*schema.ParameterInfo{},
			Summarize: func(string) string {
				return "扫描本地沙箱目录与临时缓存磁盘占用"
			},
			Execute: execInspectSandboxCache,
		},
		{
			Name:        "cleanup_sandbox_cache",
			DisplayName: "清理沙箱缓存",
			Group:       ToolGroupMaintenance,
			BaseRisk:    RiskWrite,
			Description: "安全清理超过保留期的历史 QA 沙箱目录、临时沙箱缓存、孤儿上传残片 (.upload-*) 与空目录，自动跳过并保护正在运行中的 QA 沙箱与正常会话数据。",
			Params: map[string]*schema.ParameterInfo{
				"max_age_hours": {
					Type: schema.Integer,
					Desc: "沙箱缓存保留时长（小时，默认 24；设为 0 或配合 force_all=true 可清理全部非运行中的历史沙箱）",
				},
				"force_all": {
					Type: schema.Boolean,
					Desc: "是否忽略保留时长强制清理全部非运行中的历史沙箱缓存（默认 false）",
				},
				"include_orphan_temp": {
					Type: schema.Boolean,
					Desc: "是否同时清理上传临时残片 (.upload-*) 与空目录（默认 true）",
				},
				"include_unbound_attachments": {
					Type: schema.Boolean,
					Desc: "是否同时清理超期未绑定附件与已删除会话的关联附件（默认 false）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					MaxAgeHours int  `json:"max_age_hours"`
					ForceAll    bool `json:"force_all"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.ForceAll {
					return "强制清理全部非运行中的历史沙箱缓存"
				}
				if a.MaxAgeHours > 0 {
					return fmt.Sprintf("清理超过 %d 小时的历史沙箱缓存", a.MaxAgeHours)
				}
				return "按默认策略清理历史沙箱缓存"
			},
			Execute: execCleanupSandboxCache,
		},
	}
}

func execInspectSandboxCache(ctx context.Context, _ string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.SandboxCleaner == nil {
		return &ToolResult{Output: "沙箱缓存清理服务未初始化", IsError: true}, nil
	}
	res, err := execCtx.SandboxCleaner.InspectSandboxCache(ctx)
	if err != nil {
		return &ToolResult{Output: "巡检沙箱缓存失败: " + err.Error(), IsError: true}, nil
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	return &ToolResult{Output: string(b)}, nil
}

func execCleanupSandboxCache(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.SandboxCleaner == nil {
		return &ToolResult{Output: "沙箱缓存清理服务未初始化", IsError: true}, nil
	}
	var args struct {
		MaxAgeHours               *int  `json:"max_age_hours"`
		ForceAll                  bool  `json:"force_all"`
		IncludeOrphanTemp         *bool `json:"include_orphan_temp"`
		IncludeUnboundAttachments *bool `json:"include_unbound_attachments"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析沙箱清理参数失败: %w", err)
	}
	maxAgeHours := 24
	if args.MaxAgeHours != nil && *args.MaxAgeHours >= 0 {
		maxAgeHours = *args.MaxAgeHours
	}
	includeOrphanTemp := true
	if args.IncludeOrphanTemp != nil {
		includeOrphanTemp = *args.IncludeOrphanTemp
	}
	includeUnbound := false
	if args.IncludeUnboundAttachments != nil {
		includeUnbound = *args.IncludeUnboundAttachments
	}

	res, err := execCtx.SandboxCleaner.CleanSandboxCache(ctx, maxAgeHours, args.ForceAll, includeOrphanTemp, includeUnbound)
	if err != nil {
		return &ToolResult{Output: "清理沙箱缓存失败: " + err.Error(), IsError: true}, nil
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	return &ToolResult{Output: string(b)}, nil
}
