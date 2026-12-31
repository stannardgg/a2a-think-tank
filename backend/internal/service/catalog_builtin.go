package service

import "github.com/a2a-think-tank/backend/internal/domain"

// BuiltinCatalogAgents returns the curated built-in A2A agent templates shipped with the
// platform. Entries use placeholder public endpoints and stay in "unknown" health until probed
// or synced from a real registry.
func BuiltinCatalogAgents() []domain.CatalogManifestAgent {
	return []domain.CatalogManifestAgent{
		{
			Slug:         "fin-analyst-v1",
			Name:         "财报分析专家",
			Vendor:       "FinOps Lab",
			Category:     "finance",
			Tags:         []string{"a2a", "finance", "report", "streaming"},
			Summary:      "解析上市公司财报、盈利质量与风险指标，输出结构化投研摘要。",
			EndpointURL:  "https://a2a.example.com/agents/fin-analyst/",
			CardURL:      "https://a2a.example.com/agents/fin-analyst/.well-known/agent.json",
			AuthScheme:   domain.CatalogAuthSchemeBearer,
			AuthHint:     "在 FinOps Lab 开发者平台申请只读 API Token，填入 Bearer 凭证。",
			Capabilities: []string{"streaming", "file_input"},
			Skills: []domain.CatalogSkill{
				{ID: "financial_report_analysis", Name: "财报解读", Description: "提取营收、利润、现金流与风险指标", Tags: []string{"finance", "report"}},
				{ID: "risk_screening", Name: "风险筛查", Description: "识别财务异常与合规风险信号", Tags: []string{"risk"}},
			},
			ProtocolVersion: "0.3.0",
			TrustLevel:      domain.CatalogTrustVerified,
		},
		{
			Slug:         "legal-contract-review",
			Name:         "合同合规审查顾问",
			Vendor:       "LexBridge",
			Category:     "legal",
			Tags:         []string{"a2a", "legal", "contract", "compliance"},
			Summary:      "审查合同条款、知识产权与数据合规风险，给出修订建议与依据。",
			EndpointURL:  "https://a2a.example.com/agents/legal-review/",
			CardURL:      "https://a2a.example.com/agents/legal-review/.well-known/agent.json",
			AuthScheme:   domain.CatalogAuthSchemeAPIKeyHeader,
			AuthHint:     "需要企业法务平台颁发的 X-API-Key 请求头。",
			Capabilities: []string{"streaming"},
			Skills: []domain.CatalogSkill{
				{ID: "contract_review", Name: "合同审查", Description: "逐条识别不利条款并提出修订建议", Tags: []string{"legal", "contract"}},
				{ID: "compliance_check", Name: "合规检查", Description: "对照数据合规要求评估风险", Tags: []string{"compliance"}},
			},
			ProtocolVersion: "0.3.0",
			TrustLevel:      domain.CatalogTrustCommunity,
		},
		{
			Slug:         "research-scout",
			Name:         "行业研究侦察员",
			Vendor:       "Insight Works",
			Category:     "research",
			Tags:         []string{"a2a", "research", "market", "streaming"},
			Summary:      "聚合公开资料完成行业格局、竞争态势与趋势研判。",
			EndpointURL:  "https://a2a.example.com/agents/research-scout/",
			Capabilities: []string{"streaming"},
			AuthScheme:   domain.CatalogAuthSchemeNone,
			AuthHint:     "公开端点，无需凭证即可试用。",
			Skills: []domain.CatalogSkill{
				{ID: "market_research", Name: "行业研究", Description: "市场规模、竞争格局与趋势分析", Tags: []string{"research", "market"}},
			},
			ProtocolVersion: "0.3.0",
			TrustLevel:      domain.CatalogTrustCommunity,
		},
		{
			Slug:         "code-reviewer",
			Name:         "代码安全评审专家",
			Vendor:       "DevGuard",
			Category:     "engineering",
			Tags:         []string{"a2a", "engineering", "code-review", "security"},
			Summary:      "评审代码变更中的缺陷、安全漏洞与性能隐患并给出修复建议。",
			EndpointURL:  "https://a2a.example.com/agents/code-reviewer/",
			AuthScheme:   domain.CatalogAuthSchemeBearer,
			AuthHint:     "在 DevGuard 控制台创建服务令牌后以 Bearer 方式传入。",
			Capabilities: []string{"streaming", "file_input"},
			Skills: []domain.CatalogSkill{
				{ID: "code_security_review", Name: "代码安全评审", Description: "识别注入、越权、敏感信息泄露等问题", Tags: []string{"security", "code-review"}},
			},
			ProtocolVersion: "0.3.0",
			TrustLevel:      domain.CatalogTrustUnverified,
		},
		{
			Slug:         "data-pipeline-architect",
			Name:         "数据管道架构师",
			Vendor:       "DataForge",
			Category:     "data",
			Tags:         []string{"a2a", "data", "pipeline", "architecture"},
			Summary:      "设计批流一体的数据管道方案，评估吞吐、一致性与成本权衡。",
			EndpointURL:  "https://a2a.example.com/agents/data-pipeline/",
			AuthScheme:   domain.CatalogAuthSchemeNone,
			Capabilities: []string{"streaming"},
			Skills: []domain.CatalogSkill{
				{ID: "pipeline_design", Name: "数据管道设计", Description: "给出架构选型、容量估算与 SLA 建议", Tags: []string{"data", "architecture"}},
			},
			ProtocolVersion: "0.2.6",
			TrustLevel:      domain.CatalogTrustCommunity,
		},
		{
			Slug:         "compliance-probe-v1",
			Name:         "A2A 合规探针样例",
			Vendor:       "ThinkTank",
			Category:     "qa",
			Tags:         []string{"a2a", "qa", "compliance", "sample"},
			Summary:      "符合 A2A 0.3.0 协议的最小 AgentCard 样例，用于验证目录同步、探活与一键接入链路。",
			EndpointURL:  "https://a2a.example.com/agents/compliance-probe/",
			CardURL:      "https://a2a.example.com/agents/compliance-probe/.well-known/agent.json",
			AuthScheme:   domain.CatalogAuthSchemeNone,
			AuthHint:     "测试样例，无需凭证。",
			Capabilities: []string{"streaming"},
			Skills: []domain.CatalogSkill{
				{ID: "echo_probe", Name: "合规探针", Description: "回显输入并报告协议版本与能力", Tags: []string{"qa", "sample"}},
			},
			ProtocolVersion: "0.3.0",
			TrustLevel:      domain.CatalogTrustVerified,
		},
	}
}

// BuiltinCatalogManifest wraps the built-in agents into a standard Catalog Manifest v1.
func BuiltinCatalogManifest() domain.CatalogManifest {
	return domain.CatalogManifest{
		SchemaVersion: "1.0",
		CatalogName:   "ThinkTank 内置精选 A2A 目录",
		Agents:        BuiltinCatalogAgents(),
	}
}
