# Global Skills System Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Port Antigravity's global skills (excluding `design-taste-frontend`) into `a2a-think-tank`'s runtime skills directory and build full backend + macOS UI support for managing global skills and equipping them per specialist Agent.

**Architecture:** A filesystem-backed `GlobalSkillService` scans `<data-dir>/skills/` (or `global_skills_dir` setting) and serves cached metadata, file reading with symlink/traversal containment, prompt builders, and sync. Hosted Harness agents receive a progressive-disclosure catalog plus approval-free read-only `load_skill` / `read_skill_file` tools scoped to their equipped `GlobalSkills`, while non-Harness hosted agents inline equipped `SKILL.md` files up to a 24,000-rune budget.

**Tech Stack:** Go 1.26, Gin, GORM/SQLite (FTS5), CloudWeGo Eino, `gopkg.in/yaml.v3`, Swift 6 / SwiftUI (macOS 14+).

**Spec:** `docs/superpowers/specs/2026-12-31-global-skills-design.md`

## Global Constraints

- Default global skills directory is `<data-dir>/skills/` (`~/Library/Application Support/ThinkTank/skills/` on macOS), overridable by `--skills-dir`, `THINKTANK_SKILLS_DIR`, or `global_skills_dir` setting.
- Exclude `design-taste-frontend` when porting from `~/.gemini/config/skills/`; never modify `~/.gemini/config/skills/`.
- Existing `Agent.Skills` (`AgentSkillSpec` / `AgentCard.Skills`) must remain untouched and backward-compatible.
- Backend tests must run with `CGO_ENABLED=1 go test -tags sqlite_fts5 ./...`.
- No new external Go or Swift dependencies may be added (`gopkg.in/yaml.v3` is already in `backend/go.mod`).

## Review Focus

1. **Directory slug vs frontmatter `name` mismatch** (e.g. folder `academic-anthropologist` has `name: agency-anthropologist`): `Resolve`, `ReadSkill`, and `ReadSkillFile` must accept either `id` or `name` (case-insensitive) while authorizing against canonical `id`.
2. **Malformed YAML frontmatter** (e.g. unquoted colons in `description`): scanner must fall back cleanly without dropping the skill or aborting directory scan.
3. **Path traversal & symlink escape in `read_skill_file`**: `../`, absolute paths, NUL bytes, and symlinks pointing outside the skill directory must be rejected; reading a skill not equipped by the agent must be denied.
4. **Deleted/uninstalled skill still referenced by an Agent**: runtime prompt builder and UI must gracefully skip missing skill IDs without erroring, and the Agent form must let the user remove stale IDs.
5. **Approval policy & QA `TestContext` interaction**: `load_skill` and `read_skill_file` must execute without approval prompts even when `approval_policy == "always_ask"` or inside a scoped QA `TestContext`.

---

### Task 1: Port Antigravity Global Skills to ThinkTank Runtime Directory

**Files:**
- Target: `/Users/Admin/Library/Application Support/ThinkTank/skills/`

- [ ] **Step 1: Copy Antigravity global skills excluding `design-taste-frontend`**

Run `rsync -a --exclude='design-taste-frontend' /Users/Admin/.gemini/config/skills/ "/Users/Admin/Library/Application Support/ThinkTank/skills/"`.

- [ ] **Step 2: Verify ported directory**

Verify count is 84 directories, `design-taste-frontend` does not exist in target, and every ported directory contains `SKILL.md`.

---

### Task 2: Config, Domain Models, and `GlobalSkillService` (TDD)

**Files:**
- Modify: `backend/internal/config/config.go`
- Create: `backend/internal/domain/global_skill.go`
- Modify: `backend/internal/domain/models.go`
- Create: `backend/internal/service/global_skill_service.go`
- Test: `backend/internal/service/global_skill_service_test.go`

**Interfaces:**
- Produces:
  - `config.Config.SkillsDir string`, `(*config.Config).DefaultSkillsDir() string`
  - `domain.GlobalSkill`, `domain.GlobalSkillDetail`, `domain.GlobalSkillsSyncResult`
  - `domain.Agent.GlobalSkillsJSON string`, `domain.Agent.GlobalSkills []string`
  - `service.NewGlobalSkillService(defaultDir string, settingRepo *repository.SettingRepo) *service.GlobalSkillService`
  - `(*GlobalSkillService).EffectiveDir(ctx) string`
  - `(*GlobalSkillService).DefaultDir() string`
  - `(*GlobalSkillService).SetDir(ctx, rawDir) (string, error)`
  - `(*GlobalSkillService).Refresh(ctx) ([]domain.GlobalSkill, error)`
  - `(*GlobalSkillService).List(ctx) ([]domain.GlobalSkill, error)`
  - `(*GlobalSkillService).GetDetail(ctx, idOrName) (*domain.GlobalSkillDetail, error)`
  - `(*GlobalSkillService).ReadSkill(ctx, allowedIDs, idOrName) (string, string, []string, error)`
  - `(*GlobalSkillService).ReadSkillFile(ctx, allowedIDs, idOrName, relPath, startLine, endLine) (string, error)`
  - `(*GlobalSkillService).BuildProgressivePrompt(ctx, enabledIDs) string`
  - `(*GlobalSkillService).BuildInlinePrompt(ctx, enabledIDs, maxRunes) string`
  - `(*GlobalSkillService).SyncFromDirectory(ctx, sourceDir, overwrite, exclude) (*domain.GlobalSkillsSyncResult, error)`

- [ ] **Step 1: Write failing unit tests in `backend/internal/service/global_skill_service_test.go`**

Tests covering:
- `TestGlobalSkillService_ScanAndFrontmatterFallback` (valid YAML, folded description, slug != frontmatter name like `academic-anthropologist` / `agency-anthropologist`, malformed YAML fallback, skipping non-skill dirs).
- `TestGlobalSkillService_AuthorizationAndPathTraversal` (equipped vs unequipped skill denial, `..` traversal rejection, absolute path rejection, symlink escape rejection, line range slicing).
- `TestGlobalSkillService_PromptBuilders` (progressive catalog format, skipping missing/deleted skill IDs gracefully, inline fallback budget truncation).
- `TestGlobalSkillService_SyncAndDirOverride` (sync with `exclude: ["design-taste-frontend"]`, skip existing unless `overwrite=true`, switching `SetDir` and resetting to default).

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 ./internal/service -run TestGlobalSkillService`
Expected: FAIL (undefined types/functions).

- [ ] **Step 3: Implement config, domain types, and `GlobalSkillService`**

Update `backend/internal/config/config.go`, `backend/internal/domain/models.go`, create `backend/internal/domain/global_skill.go` and `backend/internal/service/global_skill_service.go`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 -v ./internal/service -run TestGlobalSkillService`
Expected: PASS.

---

### Task 3: Agent Persistence, Harness Skill Tools, Safety, and Hosted Plain-Chat Integration (TDD)

**Files:**
- Modify: `backend/internal/service/agent_service.go`
- Modify: `backend/internal/harness/types.go`
- Create: `backend/internal/harness/tools_skills.go`
- Modify: `backend/internal/harness/registry.go`
- Modify: `backend/internal/harness/safety.go`
- Modify: `backend/internal/harness/runner.go`
- Modify: `backend/internal/harness/runner_context.go`
- Modify: `backend/internal/a2a/hosted/server.go`
- Test: `backend/internal/harness/tools_skills_test.go`

**Interfaces:**
- Consumes: `service.GlobalSkillService`
- Produces:
  - `service.CreateAgentInput.GlobalSkills []string`, `service.UpdateAgentInput.GlobalSkills *[]string`
  - `harness.ToolGroupSkills = "skills"`, `harness.SkillProvider` interface
  - `(*harness.Runner).SetSkillProvider(p harness.SkillProvider)`
  - `hosted.SkillPromptProvider` interface, `(*hosted.Server).SetSkillProvider(p hosted.SkillPromptProvider)`

- [ ] **Step 1: Write failing tests in `backend/internal/harness/tools_skills_test.go`**

Tests covering:
- `TestSkillTools_SafetyExemptUnderAlwaysAskAndTestContext` (verifies `load_skill` and `read_skill_file` have `Allowed: true, RequiresApproval: false` under `always_ask` and active QA `TestContext`).
- `TestSkillTools_RunnerAutoEnablesAndExecutesMockHarness` (verifies Harness agent with `GlobalSkills: ["brainstorming"]` auto-enables `skills` group, injects progressive prompt, executes `load_skill` and `read_skill_file` via mock harness, and rejects unequipped skill).

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 ./internal/harness -run TestSkillTools`
Expected: FAIL.

- [ ] **Step 3: Implement Agent service persistence, Harness tools/runner/safety, and Hosted Server plain-chat inline injection**

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 -v ./internal/harness -run TestSkillTools`
Expected: PASS.

---

### Task 4: HTTP Skills API & Server Wiring (TDD)

**Files:**
- Create: `backend/internal/transport/http/handler/skills.go`
- Modify: `backend/internal/transport/http/handler/handler.go`
- Modify: `backend/cmd/server/main.go`
- Test: `backend/internal/transport/http/skills_test.go`

**Interfaces:**
- Consumes: `service.GlobalSkillService`, `service.AgentService`
- Produces:
  - `GET /api/v1/skills`
  - `GET /api/v1/skills/:id`
  - `POST /api/v1/skills/refresh`
  - `PUT /api/v1/skills/config`
  - `POST /api/v1/skills/sync`

- [ ] **Step 1: Write failing HTTP integration test in `backend/internal/transport/http/skills_test.go`**

Tests covering:
- Listing/refreshing/getting detail of global skills over authenticated HTTP.
- Syncing from a temp source dir with `exclude: ["design-taste-frontend"]`.
- Creating & updating a hosted Agent with `global_skills` and verifying persistence on `GET /api/v1/agents/:id`.
- Updating `skills_dir` via `PUT /api/v1/skills/config`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 ./internal/transport/http -run TestSkillsAPI`
Expected: FAIL.

- [ ] **Step 3: Implement `handler/skills.go`, wire into `handler/handler.go` and `cmd/server/main.go`**

- [ ] **Step 4: Run full backend test suite**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 ./...`
Expected: All packages PASS.

---

### Task 5: macOS SwiftUI Client — Models, API Client, ViewModel, Settings Tab, and Agent Skill Picker

**Files:**
- Modify: `macos-app/Sources/ThinkTankApp/Models/Models.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Core/APIClient.swift`
- Modify: `macos-app/Sources/ThinkTankApp/ViewModels/ThinkTankViewModel.swift`
- Create: `macos-app/Sources/ThinkTankApp/Views/GlobalSkillsSettingsView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/SettingsView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/Views/AgentFormView.swift`
- Modify: `macos-app/Sources/ThinkTankApp/App/ThinkTankApp.swift`

- [ ] **Step 1: Add `GlobalSkillModel`, `GlobalSkillDetailModel`, response structs, and `AgentModel.globalSkills` in `Models.swift`**

- [ ] **Step 2: Add global skills endpoints and `global_skills` agent payload fields in `APIClient.swift`**

- [ ] **Step 3: Add global skills state and actions in `ThinkTankViewModel.swift`**

- [ ] **Step 4: Create `GlobalSkillsSettingsView.swift` and wire **全局 Skills** tab into `SettingsView.swift`**

- [ ] **Step 5: Add **全局 Skills 装备** multi-select picker in `AgentFormView.swift` and pass skills from `ThinkTankApp.swift`**

- [ ] **Step 6: Build macOS app to verify Swift compilation**

Run: `cd macos-app && CLANG_MODULE_CACHE_PATH=/tmp/thinktank-clang-cache swift build --disable-sandbox`
Expected: Build completes with zero errors.

---

### Task 6: End-to-End Verification & Build Bundle

- [ ] **Step 1: Run full Go backend test suite**

Run: `cd backend && CGO_ENABLED=1 go test -tags sqlite_fts5 ./...`
Expected: All tests PASS.

- [ ] **Step 2: Build full macOS app bundle via `./scripts/build-app.sh`**

Run: `./scripts/build-app.sh`
Expected: `dist/ThinkTank.app` built cleanly.

- [ ] **Step 3: Live smoke test against compiled `thinktank-server` pointing at `~/Library/Application Support/ThinkTank`**

Verify `GET /api/v1/skills` returns 84 ported skills (excluding `design-taste-frontend`) and `GET /api/v1/skills/brainstorming` returns full `SKILL.md` detail.
