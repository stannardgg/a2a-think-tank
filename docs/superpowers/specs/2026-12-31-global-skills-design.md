# Global Skills System Design for `a2a-think-tank`

Date: 2026-12-31
Status: Approved

## 1. Intent & Why

Port the user's curated local Antigravity global skills (`~/.gemini/config/skills/`, excluding `design-taste-frontend`) into `a2a-think-tank`, and add a first-class global skills management and per-agent selection system so each hosted specialist Agent can equip only the skills relevant to its role without bloating every agent's context window.

## 2. Goals, Non-Goals & Anti-Goals

### Goals
- **Global Skills Directory (Scheme A)**: Default runtime directory `<data-dir>/skills/` (macOS: `~/Library/Application Support/ThinkTank/skills/`), overridable via `--skills-dir`, `THINKTANK_SKILLS_DIR`, or the Settings UI (`global_skills_dir`).
- **One-Time Migration + Reusable Sync**: Copy 84 skills from `~/.gemini/config/skills/` (excluding `design-taste-frontend`) into `~/Library/Application Support/ThinkTank/skills/` without modifying the source directory, and expose a reusable sync API + UI action.
- **Per-Agent Skill Selection**: Each hosted Agent persists an ordered, deduplicated list of enabled global skill IDs (`global_skills_json` / `global_skills`), independent of existing A2A protocol `Agent.Skills` (`AgentCard.Skills`).
- **Dual-Mode Runtime Injection**:
  - **Harness-enabled hosted agents (Progressive Disclosure)**: Inject only a lightweight catalog (`id`, `name`, `description`, `dir_path`) of the agent's equipped skills into the system prompt, and automatically enable two approval-free read-only tools (`load_skill`, `read_skill_file`) strictly scoped to that agent's equipped skill directories.
  - **Plain-chat hosted agents (Inline Fallback)**: Inline the equipped skills' `SKILL.md` bodies into the system prompt within a 24,000-rune budget (with truncation note when exceeded).
- **Native macOS Management UI**:
  - New **全局 Skills** tab in `SettingsView` to inspect directory path, open in Finder, change/reset directory, refresh index, sync from Antigravity, search skills, and preview `SKILL.md` + supporting files.
  - New **全局 Skills 装备** multi-select picker in `AgentFormView` (under `工具与技能`) with search, filter selected, select-all/clear, mode hint, and stale-skill cleanup.

### Non-Goals
- Editing `SKILL.md` files inside the macOS app (users edit files in Finder / external editor and click Refresh).
- Applying global skills to remote A2A agents (remote agents manage their own prompts/tools).
- Injecting global skills into A2A `AgentCard.Skills` (kept separate to preserve A2A triage compatibility).

### Anti-Goals
- Copying 149 MB (or `design-taste-frontend`'s 111 MB assets) into the Git repository.
- Letting an agent read arbitrary filesystem paths via `read_skill_file` (must block `..`, absolute paths, symlinks escaping the skill root, and unequipped skill IDs).
- Blocking skill reads behind manual approval dialogs when `approval_policy` is `always_ask` or `ask_writes`.

## 3. Approaches Considered

| Approach | Summary | Trade-offs | Decision |
| :--- | :--- | :--- | :--- |
| **A. App Data Dir (`<data-dir>/skills/`) + Progressive Disclosure** | Store skills alongside `thinktank.db` & `attachments/`; Harness agents load on demand via read-only tools; plain-chat agents inline with rune budget. | Keeps Git repo clean and `ThinkTank.app` self-contained; avoids blowing context windows when equipping many skills. | **Selected** |
| **B. Repo Dir (`./skills/`)** | Store skills inside the project checkout. | Bloats repo or breaks standalone `ThinkTank.app` launched outside source tree. | Rejected |
| **C. Always Inline All Equipped `SKILL.md`** | Always concatenate full `SKILL.md` files into system prompt. | Wastes tens of thousands of tokens per turn for Harness agents with 5+ skills and cannot reach `references/` or `scripts/`. | Rejected (used only as budgeted fallback for non-Harness agents) |

## 4. Technical Design

### 4.1 Global Skills Directory & Parsing
- Directory structure: `<skills-dir>/<skill-id>/SKILL.md`, optional `scripts/`, `references/`, `examples/`, `resources/`, `assets/`.
- Canonical key: `id` = directory basename (`<skill-id>`), guaranteed unique.
- Frontmatter parsing: YAML block delimited by leading `---` ... `---` parsed via `gopkg.in/yaml.v3` (`name`, `description`, `license`), with a tolerant line-based fallback if a `SKILL.md` has non-strict YAML. `name` defaults to `id`.
- Lookup (`Resolve`): matches exact `id`, case-insensitive `id`, exact `name`, then case-insensitive `name` (handles cases like directory `academic-anthropologist` with frontmatter `name: agency-anthropologist`).

### 4.2 Data Persistence & APIs
- `domain.Agent` gains `GlobalSkillsJSON string` (`gorm:"type:text"`) and `GlobalSkills []string` (`gorm:"-" json:"global_skills,omitempty"`). SQLite `AutoMigrate` adds the column non-destructively.
- `AppSetting` key `"global_skills_dir"` stores an optional user-overridden path.
- REST endpoints under `/api/v1/skills`:
  - `GET /api/v1/skills` — list installed skills and directory metadata
  - `GET /api/v1/skills/:id` — get single skill detail (`SKILL.md` + relative file list)
  - `POST /api/v1/skills/refresh` — rescan directory
  - `PUT /api/v1/skills/config` — update/reset `global_skills_dir`
  - `POST /api/v1/skills/sync` — copy skills from source directory (default `~/.gemini/config/skills`) with `overwrite` and `exclude` options

### 4.3 Runtime Execution & Security
- `harness.ToolGroupSkills = "skills"` with two `RiskRead` tools:
  - `load_skill(name)`
  - `read_skill_file(name, path, start_line?, end_line?)`
- `harness.Runner.Run` auto-enables `ToolGroupSkills` and appends the progressive skill index prompt whenever `len(req.Agent.GlobalSkills) > 0` and a `SkillProvider` is wired.
- `EvaluateSafetyWithContext` exempts `ToolGroupSkills` from approval prompts (`Allowed: true, RequiresApproval: false, EffectiveRisk: RiskRead`) because the user explicitly authorized those skills on the agent and tools are strictly read-only.
- `ReadSkill` / `ReadSkillFile` enforce:
  1. Target skill ID must be in `allowedSkillIDs`.
  2. Relative path must not be absolute, contain `..`, or contain NUL bytes.
  3. Resolved real path (`filepath.EvalSymlinks`) must stay strictly inside the skill's resolved `DirPath`.
  4. Reject binary files (NUL byte check) and cap returned size (`SKILL.md`: 256 KB, supporting file: 64 KB).
- Plain-chat hosted agents (`hosted.Server` non-harness path) append `BuildInlinePromptSection(ctx, agent.GlobalSkills, 24000)` to `systemPrompt`.

### 4.4 macOS App UI
- `SettingsView` adds a 5th tab **全局 Skills** backed by `GlobalSkillsSettingsView`.
- `AgentFormView` adds **全局 Skills 装备** under tab **工具与技能**, separate from **A2A 声明技能**, preserving backward compatibility for all existing agents and remote agents.
