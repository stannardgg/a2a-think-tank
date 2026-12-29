package regression_probe

// 定向回归探针：Scope URL 提取污染（关联历史确认缺陷 finding_ca77c3f4）
// 运行： go test -count=1 -v ./internal/regression_probe/
// 断言口径：仅依赖被测包真实导出函数 domain.ExtractURLsFromText，
//          用标准库 net/url 证明"被污染的提取结果"根本不是一个合法 URL。

import (
	"net/url"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// 总控 Agent 上一轮实际提交的任务描述原文片段（含裸 host:port + 全角括号 + 中文句号）
const orchestratorTaskText = "编排隔离测试：基址 http://127.0.0.1:49990（PID 7277 --port 0）。" +
	"目标 http://127.0.0.1:49990。请自建沙箱，严禁触碰 18101。"

func TestScopeURLExtractionPollution(t *testing.T) {
	got := domain.ExtractURLsFromText(orchestratorTaskText)
	t.Logf("输入全文 = %s", orchestratorTaskText)
	for i, u := range got {
		t.Logf("  ExtractURLsFromText[%d] = %q", i, u)
	}

	var polluted []string
	for _, u := range got {
		if strings.ContainsAny(u, "（）。、，　") || strings.Contains(u, " PID") {
			polluted = append(polluted, u)
		}
	}
	if len(polluted) > 0 {
		t.Errorf("URL 提取结果残留中文标点/散文 token（TrimRight 裁剪集只覆盖 ASCII）: %q", polluted)
	}

	// 独立证明被污染串不是合法 URL：net/url 解析后 host/port 已失真
	for _, u := range got {
		parsed, err := url.Parse(u)
		if err != nil {
			t.Logf("  url.Parse(%q) 直接失败: %v", u, err)
			continue
		}
		if parsed.Hostname() != "127.0.0.1" || parsed.Port() != "49990" {
			t.Errorf("提取串经 net/url 后 host/port 失真: raw=%q hostname=%q port=%q",
				u, parsed.Hostname(), parsed.Port())
		}
	}
}

// 描述性散文里的外网文档链接，同样会被抽出来当成"目标"参与 Scope 判定
func TestScopeExtractsProseURL(t *testing.T) {
	prose := "请参照 https://a2a-protocol.org/latest/specification/ 的 5.3 节执行回归"
	got := domain.ExtractURLsFromText(prose)
	t.Logf("散文抽取结果 = %q", got)
	if len(got) == 0 {
		t.Skip("散文未被抽取，该路径不构成误拦截")
	}
	t.Errorf("任务描述中的文档链接被当作测试目标抽取: %q —— 与显式 target_url 无关", got)
}
