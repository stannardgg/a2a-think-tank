package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
)

func writeSkillFixture(t *testing.T, root, id, content string) {
	t.Helper()
	p := filepath.Join(root, id, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestSkillsAPI_AndAgentGlobalSkillsPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "thinktank.db")
	skillsDir := filepath.Join(tmpDir, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatalf("mkdir skills: %v", err)
	}

	writeSkillFixture(t, skillsDir, "brainstorming", "---\nname: brainstorming\ndescription: Brainstorm before coding\n---\n# Brainstorming\nSteps here.\n")
	writeSkillFixture(t, skillsDir, "tdd", "---\nname: tdd\ndescription: Red-green-refactor loop\n---\n# TDD\nWrite tests first.\n")

	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = repository.CloseSQLite(db) }()

	agentRepo := repository.NewAgentRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:8080" }, nil, nil)
	globalSkillSvc := service.NewGlobalSkillService(skillsDir, settingRepo)

	const token = "test-skills-token"
	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:             db,
		AgentSvc:       agentSvc,
		GlobalSkillSvc: globalSkillSvc,
		SettingRepo:    settingRepo,
		AuthToken:      token,
		Version:        "test-skills",
	})

	doReq := func(method, path string, body any, withAuth bool) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		if withAuth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Auth guard
	if rec := doReq(http.MethodGet, "/api/v1/skills", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", rec.Code)
	}

	// 2. List skills
	rec := doReq(http.MethodGet, "/api/v1/skills", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/skills failed: %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		SkillsDir string               `json:"skills_dir"`
		Count     int                  `json:"count"`
		Items     []domain.GlobalSkill `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listResp.Count != 2 || len(listResp.Items) != 2 || listResp.SkillsDir != skillsDir {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 3. Get detail
	rec = doReq(http.MethodGet, "/api/v1/skills/brainstorming", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/skills/brainstorming failed: %d %s", rec.Code, rec.Body.String())
	}
	var detail domain.GlobalSkillDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.ID != "brainstorming" || !strings.Contains(detail.Content, "# Brainstorming") {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	// 4. Sync from source dir excluding design-taste-frontend
	srcDir := filepath.Join(tmpDir, "source-antigravity")
	writeSkillFixture(t, srcDir, "code-review", "---\nname: code-review\ndescription: Review diffs\n---\n# Review\n")
	writeSkillFixture(t, srcDir, "design-taste-frontend", "---\nname: design-taste-frontend\ndescription: Big\n---\n# Big\n")
	rec = doReq(http.MethodPost, "/api/v1/skills/sync", map[string]any{
		"source_dir": srcDir,
		"overwrite":  false,
		"exclude":    []string{"design-taste-frontend"},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/skills/sync failed: %d %s", rec.Code, rec.Body.String())
	}
	var syncResp struct {
		Result domain.GlobalSkillsSyncResult `json:"result"`
		Count  int                           `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &syncResp); err != nil {
		t.Fatalf("decode sync: %v", err)
	}
	if syncResp.Count != 3 || len(syncResp.Result.Imported) != 1 || syncResp.Result.Imported[0] != "code-review" {
		t.Fatalf("unexpected sync resp: %+v", syncResp)
	}

	// 5. Create & update hosted agent with global_skills while keeping A2A skills independent
	rec = doReq(http.MethodPost, "/api/v1/agents", map[string]any{
		"type":          "hosted",
		"role":          "specialist",
		"name":          "后端架构专家",
		"system_prompt": "你是后端架构师",
		"skills": []map[string]any{
			{"id": "api_design", "name": "API 设计", "description": "接口规范设计"},
		},
		"global_skills": []string{"brainstorming", "tdd", "brainstorming"},
	}, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/agents failed: %d %s", rec.Code, rec.Body.String())
	}
	var created domain.Agent
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created agent: %v", err)
	}
	if len(created.GlobalSkills) != 2 || created.GlobalSkills[0] != "brainstorming" || created.GlobalSkills[1] != "tdd" {
		t.Fatalf("expected deduplicated global_skills, got: %+v", created.GlobalSkills)
	}
	if len(created.Skills) != 1 || created.Skills[0].ID != "api_design" {
		t.Fatalf("expected A2A skills untouched, got: %+v", created.Skills)
	}

	// Update global_skills to a single skill, then clear
	rec = doReq(http.MethodPut, "/api/v1/agents/"+created.ID, map[string]any{
		"global_skills": []string{"code-review"},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/agents failed: %d %s", rec.Code, rec.Body.String())
	}
	var updated domain.Agent
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if len(updated.GlobalSkills) != 1 || updated.GlobalSkills[0] != "code-review" {
		t.Fatalf("expected updated global_skills=[code-review], got: %+v", updated.GlobalSkills)
	}

	rec = doReq(http.MethodPut, "/api/v1/agents/"+created.ID, map[string]any{
		"global_skills": []string{},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT clear global_skills failed: %d %s", rec.Code, rec.Body.String())
	}
	var cleared domain.Agent
	_ = json.Unmarshal(rec.Body.Bytes(), &cleared)
	if len(cleared.GlobalSkills) != 0 {
		t.Fatalf("expected cleared global_skills, got: %+v", cleared.GlobalSkills)
	}

	// 6. Change skills_dir via PUT /api/v1/skills/config and reset
	altDir := filepath.Join(tmpDir, "alt-skills")
	writeSkillFixture(t, altDir, "alt-one", "---\nname: alt-one\ndescription: Alt\n---\n# Alt\n")
	rec = doReq(http.MethodPut, "/api/v1/skills/config", map[string]any{"skills_dir": altDir}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/skills/config failed: %d %s", rec.Code, rec.Body.String())
	}
	var altResp struct {
		SkillsDir string               `json:"skills_dir"`
		Count     int                  `json:"count"`
		Items     []domain.GlobalSkill `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &altResp)
	if altResp.SkillsDir != altDir || altResp.Count != 1 || altResp.Items[0].ID != "alt-one" {
		t.Fatalf("unexpected alt config resp: %+v", altResp)
	}
}
