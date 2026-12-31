package service_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
)

func setupGlobalSkillEnv(t *testing.T) (*service.GlobalSkillService, string, *repository.SettingRepo) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "thinktank.db")
	skillsDir := filepath.Join(tmpDir, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatalf("mkdir skills: %v", err)
	}
	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })

	settingRepo := repository.NewSettingRepo(db)
	svc := service.NewGlobalSkillService(skillsDir, settingRepo)
	return svc, skillsDir, settingRepo
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestGlobalSkillService_ScanAndFrontmatterFallback(t *testing.T) {
	svc, skillsDir, _ := setupGlobalSkillEnv(t)
	ctx := context.Background()

	// 1. Standard folded YAML description + scripts/references subdirectories
	writeTestFile(t, filepath.Join(skillsDir, "brainstorming", "SKILL.md"), `---
name: brainstorming
description: >-
  Structured brainstorming workflow before building features.
license: MIT
---

# Brainstorming

Follow these steps carefully.
`)
	writeTestFile(t, filepath.Join(skillsDir, "brainstorming", "references", "checklist.md"), "# Checklist\n- Ask why")
	writeTestFile(t, filepath.Join(skillsDir, "brainstorming", "scripts", "helper.sh"), "#!/bin/sh\necho ok\n")

	// 2. Directory slug differs from frontmatter name (mirrors academic-anthropologist / agency-anthropologist)
	writeTestFile(t, filepath.Join(skillsDir, "academic-anthropologist", "SKILL.md"), `---
name: 'agency-anthropologist'
description: 'Cultural systems and ethnographic method'
---

# Anthropologist
`)

	// 3. Malformed YAML (unquoted colon inside value) must fall back cleanly instead of failing scan
	writeTestFile(t, filepath.Join(skillsDir, "quirky-skill", "SKILL.md"), `---
name: quirky-skill
description: Use this when: things have: unquoted colons
---

# Quirky Skill
Body content here.
`)

	// 4. Directory without SKILL.md and hidden directory must be ignored
	writeTestFile(t, filepath.Join(skillsDir, "not-a-skill", "README.md"), "ignored")
	writeTestFile(t, filepath.Join(skillsDir, ".hidden-skill", "SKILL.md"), "---\nname: hidden\ndescription: hidden\n---\n")

	items, err := svc.Refresh(ctx)
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 skills, got %d: %+v", len(items), items)
	}

	// Sorted alphabetically by ID
	if items[0].ID != "academic-anthropologist" || items[0].Name != "agency-anthropologist" {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if items[1].ID != "brainstorming" || !items[1].HasScripts || !items[1].HasRefs || items[1].FileCount != 2 {
		t.Fatalf("unexpected brainstorming metadata: %+v", items[1])
	}
	if items[1].License != "MIT" || !strings.Contains(items[1].Description, "Structured brainstorming") {
		t.Fatalf("unexpected brainstorming frontmatter: %+v", items[1])
	}
	if items[2].ID != "quirky-skill" || !strings.Contains(items[2].Description, "unquoted colons") {
		t.Fatalf("unexpected fallback parsing for quirky-skill: %+v", items[2])
	}

	// GetDetail resolves by either directory ID or frontmatter Name (case-insensitive)
	dByID, err := svc.GetDetail(ctx, "academic-anthropologist")
	if err != nil || dByID.ID != "academic-anthropologist" {
		t.Fatalf("GetDetail by ID failed: %v, %+v", err, dByID)
	}
	dByName, err := svc.GetDetail(ctx, "AGENCY-ANTHROPOLOGIST")
	if err != nil || dByName.ID != "academic-anthropologist" {
		t.Fatalf("GetDetail by Name failed: %v, %+v", err, dByName)
	}
}

func TestGlobalSkillService_AuthorizationAndPathTraversal(t *testing.T) {
	svc, skillsDir, _ := setupGlobalSkillEnv(t)
	ctx := context.Background()

	writeTestFile(t, filepath.Join(skillsDir, "alpha", "SKILL.md"), "---\nname: alpha-display\ndescription: alpha skill\n---\n# Alpha\nLine 2\nLine 3\n")
	writeTestFile(t, filepath.Join(skillsDir, "alpha", "references", "guide.md"), "line1\nline2\nline3\nline4\n")
	writeTestFile(t, filepath.Join(skillsDir, "beta", "SKILL.md"), "---\nname: beta\ndescription: beta skill\n---\n# Beta Secret\n")

	// Outside file to test symlink escape
	outsideSecret := filepath.Join(filepath.Dir(skillsDir), "outside_secret.txt")
	writeTestFile(t, outsideSecret, "TOP_SECRET_VALUE")
	if err := os.Symlink(outsideSecret, filepath.Join(skillsDir, "alpha", "references", "escape.txt")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if _, err := svc.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Authorized read via either ID or frontmatter name succeeds
	content, dirPath, files, err := svc.ReadSkill(ctx, []string{"alpha"}, "alpha-display")
	if err != nil {
		t.Fatalf("ReadSkill authorized failed: %v", err)
	}
	if !strings.Contains(content, "# Alpha") || !strings.HasSuffix(dirPath, "alpha") || len(files) == 0 {
		t.Fatalf("unexpected ReadSkill output: content=%q dir=%q files=%v", content, dirPath, files)
	}

	// Unequipped skill must be rejected
	if _, _, _, err := svc.ReadSkill(ctx, []string{"alpha"}, "beta"); err == nil {
		t.Fatalf("expected unequipped skill 'beta' to be rejected")
	}

	// Authorized supporting file read with line slicing
	sliced, err := svc.ReadSkillFile(ctx, []string{"alpha"}, "alpha", "references/guide.md", 2, 3)
	if err != nil {
		t.Fatalf("ReadSkillFile valid failed: %v", err)
	}
	if !strings.Contains(sliced, "line2") || !strings.Contains(sliced, "line3") || strings.Contains(sliced, "line4") {
		t.Fatalf("unexpected sliced output: %q", sliced)
	}

	// Path traversal, absolute path, and symlink escape must all fail
	badPaths := []string{
		"../beta/SKILL.md",
		"/etc/passwd",
		"references/../../outside_secret.txt",
		"references/escape.txt",
		"references/guide.md\x00.txt",
	}
	for _, p := range badPaths {
		if out, err := svc.ReadSkillFile(ctx, []string{"alpha"}, "alpha", p, 0, 0); err == nil {
			t.Fatalf("expected path %q to be rejected, got output: %q", p, out)
		}
	}
}

func TestGlobalSkillService_PromptBuilders(t *testing.T) {
	svc, skillsDir, _ := setupGlobalSkillEnv(t)
	ctx := context.Background()

	writeTestFile(t, filepath.Join(skillsDir, "tdd", "SKILL.md"), "---\nname: tdd\ndescription: Test-driven development loop.\n---\n\n# TDD\nWrite failing tests first.\n"+strings.Repeat("x", 600))
	writeTestFile(t, filepath.Join(skillsDir, "debugging", "SKILL.md"), "---\nname: debugging\ndescription: Systematic root-cause analysis.\n---\n\n# Debugging\nReproduce before fixing.\n"+strings.Repeat("y", 600))

	if _, err := svc.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Progressive prompt includes equipped installed skills and gracefully skips deleted/missing ones
	prog := svc.BuildProgressivePrompt(ctx, []string{"tdd", "missing-deleted-skill"})
	if !strings.Contains(prog, "tdd") || !strings.Contains(prog, "load_skill") || strings.Contains(prog, "missing-deleted-skill") {
		t.Fatalf("unexpected progressive prompt: %s", prog)
	}
	if strings.Contains(prog, "Write failing tests first.") {
		t.Fatalf("progressive prompt should not inline full SKILL.md body")
	}

	// Inline prompt for plain-chat agents inlines body and enforces rune budget
	inline := svc.BuildInlinePrompt(ctx, []string{"tdd", "debugging", "missing-deleted-skill"}, 350)
	if !strings.Contains(inline, "Write failing tests first.") {
		t.Fatalf("inline prompt missing first skill content: %s", inline)
	}
	if !strings.Contains(inline, "截断") {
		t.Fatalf("expected truncation notice when exceeding budget, got: %s", inline)
	}
}

func TestGlobalSkillService_SyncAndDirOverride(t *testing.T) {
	svc, _, _ := setupGlobalSkillEnv(t)
	ctx := context.Background()

	sourceDir := filepath.Join(t.TempDir(), "antigravity-skills")
	writeTestFile(t, filepath.Join(sourceDir, "brainstorming", "SKILL.md"), "---\nname: brainstorming\ndescription: brainstorm\n---\n# v1\n")
	writeTestFile(t, filepath.Join(sourceDir, "brainstorming", "scripts", "run.sh"), "echo 1")
	writeTestFile(t, filepath.Join(sourceDir, "design-taste-frontend", "SKILL.md"), "---\nname: design-taste-frontend\ndescription: large\n---\n# big\n")
	writeTestFile(t, filepath.Join(sourceDir, "tdd", "SKILL.md"), "---\nname: tdd\ndescription: tdd\n---\n# tdd\n")

	res, err := svc.SyncFromDirectory(ctx, sourceDir, false, []string{"design-taste-frontend"})
	if err != nil {
		t.Fatalf("SyncFromDirectory failed: %v", err)
	}
	if len(res.Imported) != 2 || len(res.Excluded) != 1 || res.Excluded[0] != "design-taste-frontend" {
		t.Fatalf("unexpected first sync result: %+v", res)
	}

	// Second sync without overwrite skips existing
	res2, err := svc.SyncFromDirectory(ctx, sourceDir, false, []string{"design-taste-frontend"})
	if err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	if len(res2.Imported) != 0 || len(res2.Skipped) != 2 {
		t.Fatalf("expected 2 skipped on repeat sync: %+v", res2)
	}

	// Switching skills directory via SetDir persists & rescans, empty string resets to default
	altDir := filepath.Join(t.TempDir(), "custom-skills")
	writeTestFile(t, filepath.Join(altDir, "custom-only", "SKILL.md"), "---\nname: custom-only\ndescription: custom\n---\n# custom\n")

	newDir, err := svc.SetDir(ctx, altDir)
	if err != nil || newDir != altDir {
		t.Fatalf("SetDir failed: %v, %q", err, newDir)
	}
	items, err := svc.List(ctx)
	if err != nil || len(items) != 1 || items[0].ID != "custom-only" {
		t.Fatalf("expected custom-only after SetDir, got: %v, %+v", err, items)
	}

	resetDir, err := svc.SetDir(ctx, "")
	if err != nil || resetDir != svc.DefaultDir() {
		t.Fatalf("SetDir reset failed: %v, %q", err, resetDir)
	}
	itemsAfterReset, err := svc.List(ctx)
	if err != nil || len(itemsAfterReset) != 2 {
		t.Fatalf("expected 2 synced skills after reset, got: %v, %+v", err, itemsAfterReset)
	}
}
