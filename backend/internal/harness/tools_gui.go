package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
)

func guiTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "take_screenshot",
			DisplayName: "屏幕截图",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskRead,
			Description: "静默截取当前 macOS 主屏幕画面（可指定区域），返回截图与逻辑坐标尺寸（逻辑坐标与鼠标点击坐标 1:1 对应）。需要 macOS「录屏」权限。",
			Params: map[string]*schema.ParameterInfo{
				"region_x":      {Type: schema.Integer, Desc: "可选，截取区域左上角 X 坐标（逻辑点）"},
				"region_y":      {Type: schema.Integer, Desc: "可选，截取区域左上角 Y 坐标（逻辑点）"},
				"region_width":  {Type: schema.Integer, Desc: "可选，截取区域宽度（逻辑点）"},
				"region_height": {Type: schema.Integer, Desc: "可选，截取区域高度（逻辑点）"},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					W int `json:"region_width"`
					H int `json:"region_height"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.W > 0 && a.H > 0 {
					return fmt.Sprintf("截取屏幕区域 (%dx%d)", a.W, a.H)
				}
				return "截取主屏幕画面"
			},
			Execute: execTakeScreenshot,
		},
		{
			Name:        "list_windows",
			DisplayName: "获取窗口列表",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskRead,
			Description: "列出当前屏幕上可见的应用窗口及其应用名、标题和逻辑坐标范围 (x, y, width, height)，同时返回当前最前台应用名。",
			Params:      nil,
			Summarize:   func(string) string { return "列出屏幕可见窗口与坐标" },
			Execute:     execListWindows,
		},
		{
			Name:        "mouse_click",
			DisplayName: "鼠标点击",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "在屏幕指定逻辑坐标 (x, y) 执行鼠标点击（支持左键/右键/中键，以及单击/双击/三击）。需要 macOS「辅助功能」权限。",
			Params: map[string]*schema.ParameterInfo{
				"x":      {Type: schema.Number, Desc: "目标 X 坐标（逻辑屏幕点）", Required: true},
				"y":      {Type: schema.Number, Desc: "目标 Y 坐标（逻辑屏幕点）", Required: true},
				"button": {Type: schema.String, Desc: "按键：left（默认）| right | middle", Enum: []string{"left", "right", "middle"}},
				"clicks": {Type: schema.Integer, Desc: "点击次数：1（单击，默认）| 2（双击）| 3（三击）"},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					X      float64 `json:"x"`
					Y      float64 `json:"y"`
					Button string  `json:"button"`
					Clicks int     `json:"clicks"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.Button == "" {
					a.Button = "left"
				}
				if a.Clicks <= 0 {
					a.Clicks = 1
				}
				return fmt.Sprintf("%s点击 (%.0f, %.0f) x%d", a.Button, a.X, a.Y, a.Clicks)
			},
			Execute: execMouseClick,
		},
		{
			Name:        "mouse_move",
			DisplayName: "移动鼠标",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "将鼠标指针移动到屏幕逻辑坐标 (x, y)。",
			Params: map[string]*schema.ParameterInfo{
				"x": {Type: schema.Number, Desc: "目标 X 坐标", Required: true},
				"y": {Type: schema.Number, Desc: "目标 Y 坐标", Required: true},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					X float64 `json:"x"`
					Y float64 `json:"y"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("移动鼠标到 (%.0f, %.0f)", a.X, a.Y)
			},
			Execute: execMouseMove,
		},
		{
			Name:        "mouse_drag",
			DisplayName: "鼠标拖拽",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "按住鼠标左键从 (from_x, from_y) 平滑拖拽到 (to_x, to_y)。",
			Params: map[string]*schema.ParameterInfo{
				"from_x": {Type: schema.Number, Desc: "起点 X", Required: true},
				"from_y": {Type: schema.Number, Desc: "起点 Y", Required: true},
				"to_x":   {Type: schema.Number, Desc: "终点 X", Required: true},
				"to_y":   {Type: schema.Number, Desc: "终点 Y", Required: true},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					FX float64 `json:"from_x"`
					FY float64 `json:"from_y"`
					TX float64 `json:"to_x"`
					TY float64 `json:"to_y"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("拖拽 (%.0f,%.0f) -> (%.0f,%.0f)", a.FX, a.FY, a.TX, a.TY)
			},
			Execute: execMouseDrag,
		},
		{
			Name:        "mouse_scroll",
			DisplayName: "滚动滚轮",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "在屏幕坐标 (x, y) 处滚动鼠标滚轮（delta_y > 0 向上滚，delta_y < 0 向下滚）。",
			Params: map[string]*schema.ParameterInfo{
				"x":       {Type: schema.Number, Desc: "滚动位置 X 坐标", Required: true},
				"y":       {Type: schema.Number, Desc: "滚动位置 Y 坐标", Required: true},
				"delta_x": {Type: schema.Integer, Desc: "水平滚动行数（默认 0）"},
				"delta_y": {Type: schema.Integer, Desc: "垂直滚动行数（正数向上，负数向下）", Required: true},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					X  float64 `json:"x"`
					Y  float64 `json:"y"`
					DY int     `json:"delta_y"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("在 (%.0f, %.0f) 滚动 dy=%d", a.X, a.Y, a.DY)
			},
			Execute: execMouseScroll,
		},
		{
			Name:        "keyboard_type",
			DisplayName: "键盘输入文本",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "向当前聚焦的输入框键入文本（支持中英文、符号与换行）。",
			Params: map[string]*schema.ParameterInfo{
				"text": {Type: schema.String, Desc: "要输入的文本内容", Required: true},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return "输入: " + truncateMiddle(a.Text, 80)
			},
			Execute: execKeyboardType,
		},
		{
			Name:        "key_press",
			DisplayName: "按下快捷键",
			Group:       ToolGroupGUI,
			BaseRisk:    RiskGUI,
			Description: "模拟按下单个按键或组合快捷键（如 key='c', modifiers=['cmd'] 实现复制，或 key='space', modifiers=['cmd'] 打开 Spotlight，支持 return/tab/escape/delete/up/down/left/right/f1-f12/a-z/0-9）。",
			Params: map[string]*schema.ParameterInfo{
				"key": {
					Type:     schema.String,
					Desc:     "主键名（如 return, tab, escape, space, c, v, s, f1, left, down）",
					Required: true,
				},
				"modifiers": {
					Type:     schema.Array,
					Desc:     "可选，修饰键列表：cmd / shift / alt / ctrl",
					ElemInfo: &schema.ParameterInfo{Type: schema.String},
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Key       string   `json:"key"`
					Modifiers []string `json:"modifiers"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if len(a.Modifiers) > 0 {
					return strings.Join(a.Modifiers, "+") + "+" + a.Key
				}
				return a.Key
			},
			Execute: execKeyPress,
		},
	}
}

func execTakeScreenshot(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		X int `json:"region_x"`
		Y int `json:"region_y"`
		W int `json:"region_width"`
		H int `json:"region_height"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)

	perms := CheckMacPermissions()
	tmpDir := os.TempDir()
	rawFile := filepath.Join(tmpDir, fmt.Sprintf("thinktank-shot-%d.png", time.Now().UnixNano()))
	defer os.Remove(rawFile)

	scArgs := []string{"-x", "-t", "png"}
	if args.W > 0 && args.H > 0 {
		scArgs = append(scArgs, "-R", fmt.Sprintf("%d,%d,%d,%d", args.X, args.Y, args.W, args.H))
	}
	scArgs = append(scArgs, rawFile)

	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(runCtx, "/usr/sbin/screencapture", scArgs...).CombinedOutput(); err != nil {
		return &ToolResult{
			Output:  fmt.Sprintf("截屏失败（请确认已授予 macOS「录屏与系统录音」权限）: %v %s", err, strings.TrimSpace(string(out))),
			IsError: true,
		}, nil
	}

	// Scale Retina 2x screenshots down to logical display width (capped at 1600px) & JPEG for fast multimodal transfer.
	outFile := filepath.Join(tmpDir, fmt.Sprintf("thinktank-shot-%d.jpg", time.Now().UnixNano()))
	defer os.Remove(outFile)

	targetW := perms.ScreenWidth
	if args.W > 0 {
		targetW = args.W
	}
	if targetW <= 0 || targetW > 1600 {
		targetW = 1440
	}

	mimeType := "image/jpeg"
	fileName := fmt.Sprintf("screenshot_%s.jpg", time.Now().Format("150405"))
	finalPath := outFile
	if _, err := exec.CommandContext(runCtx, "/usr/bin/sips",
		"--resampleWidth", fmt.Sprintf("%d", targetW),
		"-s", "format", "jpeg",
		"-s", "formatOptions", "78",
		rawFile, "--out", outFile,
	).CombinedOutput(); err != nil {
		// Fallback to original PNG if sips fails
		finalPath = rawFile
		mimeType = "image/png"
		fileName = fmt.Sprintf("screenshot_%s.png", time.Now().Format("150405"))
	}

	imgBytes, err := os.ReadFile(finalPath)
	if err != nil {
		return &ToolResult{Output: fmt.Sprintf("读取截图文件失败: %v", err), IsError: true}, nil
	}

	var attachmentID string
	if execCtx.SaveAttachment != nil {
		if att, err := execCtx.SaveAttachment(ctx, fileName, mimeType, bytes.NewReader(imgBytes)); err == nil && att != nil {
			attachmentID = att.ID
		}
	}

	summary := fmt.Sprintf("已截取屏幕画面 (%s, %d KB)。主屏逻辑坐标范围: (0, 0) 到 (%d, %d)，Retina 缩放倍率 %.1fx。后续 mouse_click / mouse_move 请直接使用此逻辑坐标。",
		fileName, len(imgBytes)/1024, perms.ScreenWidth, perms.ScreenHeight, perms.ScaleFactor)
	if !perms.ScreenRecording {
		summary += "\n警告：系统报告尚未授予「录屏」权限，截图可能仅包含桌面壁纸而看不到其他应用窗口。"
	}

	return &ToolResult{
		Output:            summary,
		ImageAttachmentID: attachmentID,
		ImageBase64:       base64.StdEncoding.EncodeToString(imgBytes),
		ImageMimeType:     mimeType,
		Meta: map[string]any{
			"logical_width":  perms.ScreenWidth,
			"logical_height": perms.ScreenHeight,
			"attachment_id":  attachmentID,
		},
	}, nil
}

func execListWindows(ctx context.Context, _ string, _ ExecContext) (*ToolResult, error) {
	windows := nativeListWindows()
	frontmost := quickCmdOutput(ctx, "/usr/bin/osascript", "-e", `tell application "System Events" to get name of first application process whose frontmost is true`)
	perms := CheckMacPermissions()

	payload := map[string]any{
		"frontmost_app": frontmost,
		"screen_width":  perms.ScreenWidth,
		"screen_height": perms.ScreenHeight,
		"windows":       windows,
	}
	b, _ := json.MarshalIndent(payload, "", "  ")
	return &ToolResult{Output: truncateOutput(string(b), maxToolOutputBytes)}, nil
}

func execMouseClick(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Button string  `json:"button"`
		Clicks int     `json:"clicks"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if args.Button == "" {
		args.Button = "left"
	}
	if args.Clicks <= 0 {
		args.Clicks = 1
	}
	if err := nativeMouseClick(args.X, args.Y, args.Button, args.Clicks); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已在逻辑坐标 (%.0f, %.0f) 执行 %s 键 %d 次点击", args.X, args.Y, args.Button, args.Clicks)}, nil
}

func execMouseMove(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if err := nativeMouseMove(args.X, args.Y); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已将鼠标移动到 (%.0f, %.0f)", args.X, args.Y)}, nil
}

func execMouseDrag(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		FromX float64 `json:"from_x"`
		FromY float64 `json:"from_y"`
		ToX   float64 `json:"to_x"`
		ToY   float64 `json:"to_y"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if err := nativeMouseDrag(args.FromX, args.FromY, args.ToX, args.ToY); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已从 (%.0f, %.0f) 拖拽到 (%.0f, %.0f)", args.FromX, args.FromY, args.ToX, args.ToY)}, nil
}

func execMouseScroll(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		DeltaX int     `json:"delta_x"`
		DeltaY int     `json:"delta_y"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if err := nativeMouseScroll(args.X, args.Y, args.DeltaX, args.DeltaY); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已在 (%.0f, %.0f) 滚动 (dx=%d, dy=%d)", args.X, args.Y, args.DeltaX, args.DeltaY)}, nil
}

func execKeyboardType(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if args.Text == "" {
		return nil, errors.New("text 不能为空")
	}
	if err := nativeKeyboardType(args.Text); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: fmt.Sprintf("已输入 %d 个字符", len([]rune(args.Text)))}, nil
}

func execKeyPress(_ context.Context, argsJSON string, _ ExecContext) (*ToolResult, error) {
	var args struct {
		Key       string   `json:"key"`
		Modifiers []string `json:"modifiers"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Key) == "" {
		return nil, errors.New("key 不能为空")
	}
	if err := nativeKeyPress(args.Key, args.Modifiers); err != nil {
		return &ToolResult{Output: err.Error(), IsError: true}, nil
	}
	combo := args.Key
	if len(args.Modifiers) > 0 {
		combo = strings.Join(args.Modifiers, "+") + "+" + args.Key
	}
	return &ToolResult{Output: "已按下按键: " + combo}, nil
}
