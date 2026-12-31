package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// RenderConclusionCard renders a card into markdown, json, or standalone HTML.
func RenderConclusionCard(card *domain.ConclusionCard, format string) (data []byte, contentType string, filename string, err error) {
	if card == nil {
		return nil, "", "", domain.NewValidationError("conclusion card is required")
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "markdown", "md":
		return renderCardMarkdown(card), "text/markdown; charset=utf-8", "conclusion-card-" + card.ID + ".md", nil
	case "json":
		b, mErr := json.MarshalIndent(card, "", "  ")
		if mErr != nil {
			return nil, "", "", domain.NewInternalError(mErr)
		}
		return b, "application/json; charset=utf-8", "conclusion-card-" + card.ID + ".json", nil
	case "html":
		b, hErr := renderCardHTML(card)
		if hErr != nil {
			return nil, "", "", domain.NewInternalError(hErr)
		}
		return b, "text/html; charset=utf-8", "conclusion-card-" + card.ID + ".html", nil
	default:
		return nil, "", "", domain.NewValidationError("unsupported export format %q (expected markdown, json, or html)", format)
	}
}

func renderCardMarkdown(card *domain.ConclusionCard) []byte {
	var b strings.Builder
	title := strings.TrimSpace(card.Title)
	if title == "" {
		title = "结论卡"
	}
	b.WriteString("# " + title + "\n\n")
	b.WriteString(fmt.Sprintf("- 结论卡 ID：`%s`\n- 状态：%s\n- 置信度：%s\n- 版本：v%d\n- 生成时间：%s\n",
		card.ID, card.Status, card.ConfidenceLevel, card.Version, card.CreatedAt.Format("2006-01-02 15:04:05")))
	if card.ModelUsed != "" {
		b.WriteString("- 生成模型：" + card.ModelUsed + "\n")
	}
	b.WriteString("\n## 执行摘要\n\n")
	if s := strings.TrimSpace(card.ExecutiveSummary); s != "" {
		b.WriteString(s + "\n\n")
	} else {
		b.WriteString("（无）\n\n")
	}

	b.WriteString("## 核心结论\n\n")
	if len(card.Conclusions) == 0 {
		b.WriteString("（无）\n\n")
	}
	for i, c := range card.Conclusions {
		label := c.Statement
		if strings.TrimSpace(label) == "" {
			label = "结论"
		}
		b.WriteString(fmt.Sprintf("%d. **%s**", i+1, label))
		if c.Confidence != "" {
			b.WriteString(fmt.Sprintf("（置信度：%s）", c.Confidence))
		}
		b.WriteString("\n")
		if c.Rationale != "" {
			b.WriteString("   - 依据：" + c.Rationale + "\n")
		}
		if len(c.ConsensusAgents) > 0 {
			b.WriteString("   - 共识专家：" + strings.Join(c.ConsensusAgents, "、") + "\n")
		}
		if len(c.CitationIDs) > 0 {
			b.WriteString("   - 引用：" + strings.Join(c.CitationIDs, " ") + "\n")
		}
	}
	b.WriteString("\n## 分歧\n\n")
	if len(card.Divergences) == 0 {
		b.WriteString("（无）\n\n")
	}
	for _, d := range card.Divergences {
		b.WriteString(fmt.Sprintf("- **%s**（%s）\n", d.Topic, d.ResolutionStatus))
		for _, p := range d.Positions {
			name := p.AgentName
			if name == "" {
				name = p.AgentID
			}
			if name == "" {
				name = "专家"
			}
			b.WriteString(fmt.Sprintf("  - %s：%s — %s", name, p.Stance, p.Argument))
			if len(p.CitationIDs) > 0 {
				b.WriteString(" " + strings.Join(p.CitationIDs, " "))
			}
			b.WriteString("\n")
		}
		if d.SuggestedTiebreaker != "" {
			b.WriteString("  - 建议裁决方式：" + d.SuggestedTiebreaker + "\n")
		}
	}
	b.WriteString("\n## 证据\n\n")
	if len(card.Evidences) == 0 {
		b.WriteString("（无）\n\n")
	}
	for _, e := range card.Evidences {
		verified := "服务端未核验"
		if e.VerifiedByServer {
			verified = "服务端已核验"
		}
		b.WriteString(fmt.Sprintf("- %s（%s / %s，%s）", e.Claim, e.Kind, e.Strength, verified))
		if len(e.CitationIDs) > 0 {
			b.WriteString(" " + strings.Join(e.CitationIDs, " "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## 待验证假设\n\n")
	if len(card.Hypotheses) == 0 {
		b.WriteString("（无）\n\n")
	}
	for _, h := range card.Hypotheses {
		b.WriteString(fmt.Sprintf("- [%s] %s（风险：%s）", h.Status, h.Hypothesis, h.RiskIfFalse))
		if h.VerificationMethod != "" {
			b.WriteString(" — 验证方式：" + h.VerificationMethod)
		}
		if len(h.CitationIDs) > 0 {
			b.WriteString(" " + strings.Join(h.CitationIDs, " "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## 行动项\n\n")
	if len(card.ActionItems) == 0 {
		b.WriteString("（无）\n\n")
	}
	for _, a := range card.ActionItems {
		mark := " "
		if a.Status == "done" {
			mark = "x"
		}
		owner := ""
		if a.Owner != "" {
			owner = " @" + a.Owner
		}
		b.WriteString(fmt.Sprintf("- [%s] [%s] %s%s", mark, a.Priority, a.Title, owner))
		if a.Description != "" {
			b.WriteString(" — " + a.Description)
		}
		if a.DueHint != "" {
			b.WriteString("（期限：" + a.DueHint + "）")
		}
		if len(a.CitationIDs) > 0 {
			b.WriteString(" " + strings.Join(a.CitationIDs, " "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## 引用溯源表\n\n")
	if len(card.Citations) == 0 {
		b.WriteString("（无）\n\n")
	}
	if len(card.Citations) > 0 {
		b.WriteString("| 引用 | 来源 | 原文/对象 | 位置 | 核验 |\n|---|---|---|---|---|\n")
		for _, c := range card.Citations {
			loc := ""
			if c.SourceType == domain.CitationSourceMessage && c.Verified {
				loc = fmt.Sprintf("%d-%d", c.CharStart, c.CharEnd)
			}
			verified := "未通过"
			if c.Verified {
				verified = "已核验"
			}
			quote := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(c.Quote), "\n", " "), "|", "\\|")
			if len(quote) > 160 {
				quote = quote[:160] + "…"
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n", c.CiteID, c.SourceType, quote, loc, verified))
		}
	}
	return []byte(b.String())
}

var conclusionCardHTMLTemplate = template.Must(template.New("conclusion_card").Funcs(template.FuncMap{
	"verifiedLabel": func(v bool) string {
		if v {
			return "已核验"
		}
		return "未通过"
	},
}).Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,"PingFang SC","Microsoft YaHei",sans-serif;color:#1f2937;line-height:1.65;max-width:860px;margin:32px auto;padding:0 20px;background:#fff}
h1{font-size:28px;margin:0 0 8px;border-bottom:2px solid #e5e7eb;padding-bottom:10px}
h2{font-size:19px;margin-top:28px;margin-bottom:10px;color:#111827}
.meta{color:#6b7280;font-size:13px;margin-bottom:18px}
.meta span{margin-right:14px}
.badge{display:inline-block;padding:2px 8px;border-radius:999px;font-size:12px;background:#eef2ff;color:#3730a3}
.card{border:1px solid #e5e7eb;border-radius:8px;padding:12px 14px;margin:10px 0;background:#fafafa}
.small{font-size:13px;color:#4b5563}
.table{width:100%;border-collapse:collapse;font-size:13px;margin-top:8px}
.table th,.table td{border:1px solid #e5e7eb;padding:6px 8px;text-align:left;vertical-align:top}
.table th{background:#f3f4f6}
.ok{color:#047857;font-weight:600}
.bad{color:#b91c1c;font-weight:600}
ul{padding-left:20px}
@media print{body{margin:0;max-width:none}}
</style>
</head>
<body>
<h1>{{.Title}}</h1>
<div class="meta">
  <span>ID：{{.Card.ID}}</span>
  <span>状态：{{.Card.Status}}</span>
  <span>置信度：{{.Card.ConfidenceLevel}}</span>
  <span>版本：v{{.Card.Version}}</span>
  <span>生成时间：{{.CreatedAtText}}</span>
  {{if .Card.ModelUsed}}<span>模型：{{.Card.ModelUsed}}</span>{{end}}
</div>

<h2>执行摘要</h2>
<div class="card">{{if .Card.ExecutiveSummary}}{{.Card.ExecutiveSummary}}{{else}}（无）{{end}}</div>

<h2>核心结论</h2>
{{if .Card.Conclusions}}
<ol>
{{range .Card.Conclusions}}
  <li>
    <strong>{{.Statement}}</strong>{{if .Confidence}} <span class="badge">{{.Confidence}}</span>{{end}}
    {{if .Rationale}}<div class="small">依据：{{.Rationale}}</div>{{end}}
    {{if .ConsensusAgents}}<div class="small">共识专家：{{range $i, $a := .ConsensusAgents}}{{if $i}}、{{end}}{{$a}}{{end}}</div>{{end}}
    {{if .CitationIDs}}<div class="small">引用：{{range $i, $c := .CitationIDs}}{{if $i}} {{end}}{{$c}}{{end}}</div>{{end}}
  </li>
{{end}}
</ol>
{{else}}<p>（无）</p>{{end}}

<h2>分歧</h2>
{{if .Card.Divergences}}
{{range .Card.Divergences}}
<div class="card">
  <strong>{{.Topic}}</strong> <span class="badge">{{.ResolutionStatus}}</span>
  <ul>
  {{range .Positions}}
    <li><strong>{{if .AgentName}}{{.AgentName}}{{else}}{{.AgentID}}{{end}}</strong>：{{.Stance}}{{if .Argument}} — {{.Argument}}{{end}}{{if .CitationIDs}} <span class="small">{{range $i, $c := .CitationIDs}}{{if $i}} {{end}}{{$c}}{{end}}</span>{{end}}</li>
  {{end}}
  </ul>
  {{if .SuggestedTiebreaker}}<div class="small">建议裁决方式：{{.SuggestedTiebreaker}}</div>{{end}}
</div>
{{end}}
{{else}}<p>（无）</p>{{end}}

<h2>证据</h2>
{{if .Card.Evidences}}
<ul>
{{range .Card.Evidences}}
  <li>{{.Claim}}（<span class="small">{{.Kind}} / {{.Strength}}</span>）
    {{if .VerifiedByServer}}<span class="ok">服务端已核验</span>{{else}}<span class="bad">服务端未核验</span>{{end}}
    {{if .CitationIDs}}<span class="small">{{range $i, $c := .CitationIDs}}{{if $i}} {{end}}{{$c}}{{end}}</span>{{end}}
  </li>
{{end}}
</ul>
{{else}}<p>（无）</p>{{end}}

<h2>待验证假设</h2>
{{if .Card.Hypotheses}}
<ul>
{{range .Card.Hypotheses}}
  <li><strong>{{.Hypothesis}}</strong>（状态：{{.Status}}，风险：{{.RiskIfFalse}}）{{if .VerificationMethod}}<div class="small">验证方式：{{.VerificationMethod}}</div>{{end}}</li>
{{end}}
</ul>
{{else}}<p>（无）</p>{{end}}

<h2>行动项</h2>
{{if .Card.ActionItems}}
<ul>
{{range .Card.ActionItems}}
  <li>{{if eq .Status "done"}}☑{{else}}☐{{end}} <strong>[{{.Priority}}] {{.Title}}</strong>{{if .Owner}} @{{.Owner}}{{end}}{{if .DueHint}} <span class="small">期限：{{.DueHint}}</span>{{end}}{{if .Description}}<div class="small">{{.Description}}</div>{{end}}</li>
{{end}}
</ul>
{{else}}<p>（无）</p>{{end}}

<h2>引用溯源表</h2>
{{if .Card.Citations}}
<table class="table">
<thead><tr><th>引用</th><th>来源</th><th>原文 / 对象</th><th>核验</th></tr></thead>
<tbody>
{{range .Card.Citations}}
<tr>
  <td>{{.CiteID}}</td>
  <td>{{.SourceType}}</td>
  <td>{{.Quote}}</td>
  <td class="{{if .Verified}}ok{{else}}bad{{end}}">{{verifiedLabel .Verified}}{{if .VerifyNote}}<div class="small">{{.VerifyNote}}</div>{{end}}</td>
</tr>
{{end}}
</tbody>
</table>
{{else}}<p>（无）</p>{{end}}
</body>
</html>`))

func renderCardHTML(card *domain.ConclusionCard) ([]byte, error) {
	title := strings.TrimSpace(card.Title)
	if title == "" {
		title = "结论卡"
	}
	data := struct {
		Title         string
		Card          *domain.ConclusionCard
		CreatedAtText string
	}{
		Title:         title,
		Card:          card,
		CreatedAtText: card.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	var buf bytes.Buffer
	if err := conclusionCardHTMLTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
