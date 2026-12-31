package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"gopkg.in/yaml.v3"
)

const (
	SettingKeyGlobalSkillsDir     = "global_skills_dir"
	DefaultInlineSkillPromptRunes = 24000
	maxSkillMDReadBytes           = 256 * 1024
	maxSkillFileReadBytes         = 64 * 1024
	maxSkillListedFiles           = 500
)

// GlobalSkillService discovers, caches, reads, and syncs globally installed SKILL.md packages.
type GlobalSkillService struct {
	defaultDir  string
	settingRepo *repository.SettingRepo

	mu        sync.RWMutex
	cachedDir string
	loaded    bool
	items     []domain.GlobalSkill
	byID      map[string]domain.GlobalSkill
	byIDLow   map[string]string // lower(id) -> canonical id
	byName    map[string]string // exact frontmatter name -> canonical id
	byNameLow map[string]string // lower(frontmatter name) -> canonical id
}

// NewGlobalSkillService constructs a GlobalSkillService rooted at defaultDir.
func NewGlobalSkillService(defaultDir string, settingRepo *repository.SettingRepo) *GlobalSkillService {
	return &GlobalSkillService{
		defaultDir:  expandHomeDir(strings.TrimSpace(defaultDir)),
		settingRepo: settingRepo,
	}
}

// DefaultDir returns the default global skills directory (typically <data-dir>/skills).
func (s *GlobalSkillService) DefaultDir() string {
	return s.defaultDir
}

// DefaultAntigravitySkillsDir returns the standard Antigravity global skills directory on this machine.
func DefaultAntigravitySkillsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "config", "skills")
}

// EffectiveDir resolves the active global skills directory (persisted override -> defaultDir).
func (s *GlobalSkillService) EffectiveDir(ctx context.Context) string {
	if s.settingRepo != nil {
		if m, err := s.settingRepo.GetAll(ctx); err == nil {
			if trimmed := strings.TrimSpace(m[SettingKeyGlobalSkillsDir]); trimmed != "" {
				return expandHomeDir(trimmed)
			}
		}
	}
	return s.defaultDir
}

// SetDir updates the persisted global skills directory override (empty resets to DefaultDir),
// creates the directory if missing, and refreshes the cached skill index.
func (s *GlobalSkillService) SetDir(ctx context.Context, rawDir string) (string, error) {
	trimmed := strings.TrimSpace(rawDir)
	target := s.defaultDir
	persisted := ""
	if trimmed != "" {
		if strings.ContainsRune(trimmed, 0) {
			return "", domain.NewValidationError("skills_dir contains invalid null byte")
		}
		expanded := expandHomeDir(trimmed)
		abs, err := filepath.Abs(expanded)
		if err != nil {
			return "", domain.NewValidationError("invalid skills_dir: %v", err)
		}
		target = filepath.Clean(abs)
		persisted = target
	}

	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", domain.NewValidationError("unable to create skills directory %s: %v", target, err)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", domain.NewValidationError("skills_dir must be a valid directory")
	}

	if s.settingRepo != nil {
		if err := s.settingRepo.SetMany(ctx, map[string]string{SettingKeyGlobalSkillsDir: persisted}); err != nil {
			return "", domain.NewInternalError(fmt.Errorf("persist global_skills_dir: %w", err))
		}
	}

	if _, err := s.Refresh(ctx); err != nil {
		return target, err
	}
	return target, nil
}

// List returns the cached global skills for the effective directory, scanning if needed.
func (s *GlobalSkillService) List(ctx context.Context) ([]domain.GlobalSkill, error) {
	dir := s.EffectiveDir(ctx)
	s.mu.RLock()
	if s.loaded && s.cachedDir == dir {
		out := make([]domain.GlobalSkill, len(s.items))
		copy(out, s.items)
		s.mu.RUnlock()
		return out, nil
	}
	s.mu.RUnlock()
	return s.Refresh(ctx)
}

// Refresh forces a fresh scan of the effective global skills directory and updates the cache.
func (s *GlobalSkillService) Refresh(ctx context.Context) ([]domain.GlobalSkill, error) {
	dir := s.EffectiveDir(ctx)
	items, err := scanSkillsDir(dir)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]domain.GlobalSkill, len(items))
	byIDLow := make(map[string]string, len(items))
	byName := make(map[string]string, len(items))
	byNameLow := make(map[string]string, len(items))
	for _, sk := range items {
		byID[sk.ID] = sk
		lowID := strings.ToLower(sk.ID)
		if _, exists := byIDLow[lowID]; !exists {
			byIDLow[lowID] = sk.ID
		}
		if sk.Name != "" {
			if _, exists := byName[sk.Name]; !exists {
				byName[sk.Name] = sk.ID
			}
			lowName := strings.ToLower(sk.Name)
			if _, exists := byNameLow[lowName]; !exists {
				byNameLow[lowName] = sk.ID
			}
		}
	}

	s.mu.Lock()
	s.cachedDir = dir
	s.loaded = true
	s.items = items
	s.byID = byID
	s.byIDLow = byIDLow
	s.byName = byName
	s.byNameLow = byNameLow
	out := make([]domain.GlobalSkill, len(items))
	copy(out, items)
	s.mu.Unlock()
	return out, nil
}

// Resolve looks up a skill by exact ID, case-insensitive ID, exact frontmatter Name, or case-insensitive Name.
func (s *GlobalSkillService) Resolve(ctx context.Context, idOrName string) (domain.GlobalSkill, bool) {
	key := strings.TrimSpace(idOrName)
	if key == "" {
		return domain.GlobalSkill{}, false
	}
	dir := s.EffectiveDir(ctx)
	s.mu.RLock()
	needLoad := !s.loaded || s.cachedDir != dir
	s.mu.RUnlock()
	if needLoad {
		if _, err := s.Refresh(ctx); err != nil {
			return domain.GlobalSkill{}, false
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if sk, ok := s.byID[key]; ok {
		return sk, true
	}
	low := strings.ToLower(key)
	if id, ok := s.byIDLow[low]; ok {
		return s.byID[id], true
	}
	if id, ok := s.byName[key]; ok {
		return s.byID[id], true
	}
	if id, ok := s.byNameLow[low]; ok {
		return s.byID[id], true
	}
	return domain.GlobalSkill{}, false
}

// GetDetail returns a global skill's metadata, full SKILL.md text, and sorted relative file listing.
func (s *GlobalSkillService) GetDetail(ctx context.Context, idOrName string) (*domain.GlobalSkillDetail, error) {
	sk, ok := s.Resolve(ctx, idOrName)
	if !ok {
		return nil, domain.NewNotFoundError("global skill not found: %s", idOrName)
	}
	content, err := readBoundedTextFile(sk.SkillMDPath, maxSkillMDReadBytes)
	if err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("read SKILL.md: %w", err))
	}
	files := listRelativeSkillFiles(sk.DirPath, maxSkillListedFiles)
	return &domain.GlobalSkillDetail{
		GlobalSkill: sk,
		Content:     content,
		Files:       files,
	}, nil
}

// ReadSkill loads SKILL.md for a skill authorized in allowedIDs (implements harness.SkillProvider).
func (s *GlobalSkillService) ReadSkill(ctx context.Context, allowedIDs []string, idOrName string) (string, string, []string, error) {
	sk, ok := s.Resolve(ctx, idOrName)
	if !ok {
		return "", "", nil, fmt.Errorf("未找到名为 %q 的全局 Skill", idOrName)
	}
	if !isSkillAuthorized(allowedIDs, sk.ID) {
		return "", "", nil, fmt.Errorf("当前 Agent 未装备全局 Skill %q（仅允许访问已装备的技能）", sk.ID)
	}
	content, err := readBoundedTextFile(sk.SkillMDPath, maxSkillMDReadBytes)
	if err != nil {
		return "", "", nil, fmt.Errorf("读取 SKILL.md 失败: %w", err)
	}
	files := listRelativeSkillFiles(sk.DirPath, maxSkillListedFiles)
	return content, sk.DirPath, files, nil
}

// ReadSkillFile reads a supporting file strictly within an authorized skill's directory (implements harness.SkillProvider).
func (s *GlobalSkillService) ReadSkillFile(ctx context.Context, allowedIDs []string, idOrName, relPath string, startLine, endLine int) (string, error) {
	sk, ok := s.Resolve(ctx, idOrName)
	if !ok {
		return "", fmt.Errorf("未找到名为 %q 的全局 Skill", idOrName)
	}
	if !isSkillAuthorized(allowedIDs, sk.ID) {
		return "", fmt.Errorf("当前 Agent 未装备全局 Skill %q（仅允许访问已装备的技能）", sk.ID)
	}

	targetPath, err := resolveContainedSkillFile(sk.DirPath, relPath)
	if err != nil {
		return "", err
	}

	raw, err := readBoundedTextFile(targetPath, maxSkillFileReadBytes)
	if err != nil {
		return "", err
	}
	if startLine > 0 || endLine > 0 {
		return sliceLinesWithNumbers(raw, startLine, endLine), nil
	}
	return raw, nil
}

// BuildProgressivePrompt creates the lightweight index block injected into Harness-enabled agents.
func (s *GlobalSkillService) BuildProgressivePrompt(ctx context.Context, enabledIDs []string) string {
	skills := s.resolveEnabledSkills(ctx, enabledIDs)
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[已装备的全局 Skills（渐进式按需加载）]\n")
	b.WriteString("以下专业技能已为你装备。默认仅展示名称与触发说明；当用户任务匹配某技能时，请先调用 `load_skill` 读取完整 `SKILL.md` 指南，需要查看参考文档或脚本时再调用 `read_skill_file`（两项均为免审批只读工具）：\n")
	for _, sk := range skills {
		desc := strings.TrimSpace(sk.Description)
		if desc == "" {
			desc = "无描述"
		}
		if sk.Name != "" && !strings.EqualFold(sk.Name, sk.ID) {
			b.WriteString(fmt.Sprintf("- `%s`（名称: %s）: %s [目录: %s]\n", sk.ID, sk.Name, desc, sk.DirPath))
		} else {
			b.WriteString(fmt.Sprintf("- `%s`: %s [目录: %s]\n", sk.ID, desc, sk.DirPath))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// BuildInlinePrompt creates a budgeted inline prompt section for plain-chat (non-Harness) agents.
func (s *GlobalSkillService) BuildInlinePrompt(ctx context.Context, enabledIDs []string, maxRunes int) string {
	skills := s.resolveEnabledSkills(ctx, enabledIDs)
	if len(skills) == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = DefaultInlineSkillPromptRunes
	}

	var b strings.Builder
	b.WriteString("[已装备的全局 Skills 指令]\n")
	b.WriteString("请遵循以下已为你装备的技能规范来完成用户任务：\n")

	usedRunes := utf8.RuneCountInString(b.String())
	truncated := false
	omitted := 0

	for i, sk := range skills {
		raw, err := readBoundedTextFile(sk.SkillMDPath, maxSkillMDReadBytes)
		if err != nil {
			continue
		}
		body := strings.TrimSpace(stripFrontmatter(raw))
		if body == "" {
			body = strings.TrimSpace(raw)
		}
		header := fmt.Sprintf("\n### Skill: %s (`%s`)\n", sk.Name, sk.ID)
		if strings.EqualFold(sk.Name, sk.ID) {
			header = fmt.Sprintf("\n### Skill: `%s`\n", sk.ID)
		}
		section := header + body + "\n"
		secRunes := utf8.RuneCountInString(section)

		if usedRunes+secRunes <= maxRunes {
			b.WriteString(section)
			usedRunes += secRunes
			continue
		}

		// Partial fit if we still have meaningful headroom
		remaining := maxRunes - usedRunes
		if remaining > utf8.RuneCountInString(header)+80 {
			bodyRunes := []rune(body)
			keep := remaining - utf8.RuneCountInString(header) - 4
			if keep > len(bodyRunes) {
				keep = len(bodyRunes)
			}
			b.WriteString(header)
			b.WriteString(string(bodyRunes[:keep]))
			b.WriteString("…\n")
			omitted = len(skills) - i - 1
		} else {
			omitted = len(skills) - i
		}
		truncated = true
		break
	}

	if truncated {
		note := "\n（注：已装备技能全文超出纯对话注入预算，部分内容已截断"
		if omitted > 0 {
			note += fmt.Sprintf("，另有 %d 项技能未展开", omitted)
		}
		note += "；如需按需完整加载所有技能与参考文件，请在 Agent 设置中启用工具执行 Harness。）"
		b.WriteString(note)
	}

	return strings.TrimRight(b.String(), "\n")
}

// SyncFromDirectory copies valid skill directories (containing SKILL.md) from sourceDir
// into the effective global skills directory.
func (s *GlobalSkillService) SyncFromDirectory(ctx context.Context, sourceDir string, overwrite bool, exclude []string) (*domain.GlobalSkillsSyncResult, error) {
	src := strings.TrimSpace(sourceDir)
	if src == "" {
		src = DefaultAntigravitySkillsDir()
	}
	src = expandHomeDir(src)
	if src == "" {
		return nil, domain.NewValidationError("source_dir is empty and default Antigravity skills directory could not be determined")
	}
	srcInfo, err := os.Stat(src)
	if err != nil || !srcInfo.IsDir() {
		return nil, domain.NewValidationError("源技能目录不存在或不可访问: %s", src)
	}

	targetDir := s.EffectiveDir(ctx)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("create target skills dir: %w", err))
	}

	// Guard against syncing a directory onto itself.
	if absSrc, e1 := filepath.Abs(src); e1 == nil {
		if absDst, e2 := filepath.Abs(targetDir); e2 == nil {
			if resolveRealOrClean(absSrc) == resolveRealOrClean(absDst) {
				return nil, domain.NewValidationError("源目录与当前全局 Skills 目录相同，无需同步")
			}
		}
	}

	excludeSet := make(map[string]bool, len(exclude))
	for _, ex := range exclude {
		if t := strings.TrimSpace(ex); t != "" {
			excludeSet[strings.ToLower(t)] = true
		}
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("read source skills dir: %w", err))
	}

	res := &domain.GlobalSkillsSyncResult{
		SourceDir: src,
		TargetDir: targetDir,
		Imported:  []string{},
		Skipped:   []string{},
		Excluded:  []string{},
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := filepath.Join(src, name)
		info, statErr := os.Stat(entryPath)
		if statErr != nil || !info.IsDir() {
			continue
		}
		skillMD := filepath.Join(entryPath, "SKILL.md")
		if mdInfo, mdErr := os.Stat(skillMD); mdErr != nil || mdInfo.IsDir() {
			continue
		}

		if excludeSet[strings.ToLower(name)] {
			res.Excluded = append(res.Excluded, name)
			continue
		}

		destPath := filepath.Join(targetDir, name)
		if _, existsErr := os.Stat(destPath); existsErr == nil {
			if !overwrite {
				res.Skipped = append(res.Skipped, name)
				continue
			}
			if rmErr := os.RemoveAll(destPath); rmErr != nil {
				return nil, domain.NewInternalError(fmt.Errorf("replace existing skill %s: %w", name, rmErr))
			}
		}

		if copyErr := copyDirSafe(entryPath, destPath); copyErr != nil {
			return nil, domain.NewInternalError(fmt.Errorf("copy skill %s: %w", name, copyErr))
		}
		res.Imported = append(res.Imported, name)
	}

	sort.Strings(res.Imported)
	sort.Strings(res.Skipped)
	sort.Strings(res.Excluded)

	items, err := s.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	res.Total = len(items)
	return res, nil
}

func (s *GlobalSkillService) resolveEnabledSkills(ctx context.Context, enabledIDs []string) []domain.GlobalSkill {
	if len(enabledIDs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(enabledIDs))
	out := make([]domain.GlobalSkill, 0, len(enabledIDs))
	for _, raw := range enabledIDs {
		sk, ok := s.Resolve(ctx, raw)
		if !ok || seen[sk.ID] {
			continue
		}
		seen[sk.ID] = true
		out = append(out, sk)
	}
	return out
}

func isSkillAuthorized(allowedIDs []string, canonicalID string) bool {
	for _, id := range allowedIDs {
		if strings.EqualFold(strings.TrimSpace(id), canonicalID) {
			return true
		}
	}
	return false
}

func scanSkillsDir(dir string) ([]domain.GlobalSkill, error) {
	if strings.TrimSpace(dir) == "" {
		return []domain.GlobalSkill{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []domain.GlobalSkill{}, nil
		}
		return nil, fmt.Errorf("read global skills directory %s: %w", dir, err)
	}

	items := make([]domain.GlobalSkill, 0, len(entries))
	for _, entry := range entries {
		dirName := entry.Name()
		if strings.HasPrefix(dirName, ".") {
			continue
		}
		skillDir := filepath.Join(dir, dirName)
		dirInfo, statErr := os.Stat(skillDir)
		if statErr != nil || !dirInfo.IsDir() {
			continue
		}
		skillMDPath := filepath.Join(skillDir, "SKILL.md")
		mdInfo, mdErr := os.Stat(skillMDPath)
		if mdErr != nil || mdInfo.IsDir() {
			continue
		}

		raw, readErr := readBoundedTextFile(skillMDPath, maxSkillMDReadBytes)
		if readErr != nil {
			continue
		}
		fm := parseSkillFrontmatter(raw)
		displayName := strings.TrimSpace(fm.Name)
		if displayName == "" {
			displayName = dirName
		}
		desc := collapseWhitespace(fm.Description)

		fileCount, hasScripts, hasRefs, totalSize, latestMod := inspectSkillDirStats(skillDir, mdInfo.ModTime())
		items = append(items, domain.GlobalSkill{
			ID:          dirName,
			Name:        displayName,
			Description: desc,
			DirPath:     skillDir,
			SkillMDPath: skillMDPath,
			License:     strings.TrimSpace(fm.License),
			FileCount:   fileCount,
			HasScripts:  hasScripts,
			HasRefs:     hasRefs,
			SizeBytes:   totalSize,
			UpdatedAt:   latestMod,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].ID) < strings.ToLower(items[j].ID)
	})
	return items, nil
}

type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	License     string `yaml:"license"`
}

func extractFrontmatterBlock(content string) (string, string, bool) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimPrefix(normalized, "\uFEFF")
	if !strings.HasPrefix(normalized, "---\n") && normalized != "---" {
		return "", normalized, false
	}
	rest := normalized[4:]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			fm := strings.Join(lines[:i], "\n")
			body := strings.Join(lines[i+1:], "\n")
			return fm, body, true
		}
	}
	return "", normalized, false
}

func stripFrontmatter(content string) string {
	_, body, ok := extractFrontmatterBlock(content)
	if !ok {
		return content
	}
	return body
}

func parseSkillFrontmatter(content string) skillFrontmatter {
	fmBlock, _, ok := extractFrontmatterBlock(content)
	if !ok || strings.TrimSpace(fmBlock) == "" {
		return skillFrontmatter{}
	}

	var parsed skillFrontmatter
	if err := yaml.Unmarshal([]byte(fmBlock), &parsed); err == nil {
		return parsed
	}

	// Tolerant line-based fallback for hand-edited SKILL.md files with unquoted colons.
	lines := strings.Split(fmBlock, "\n")
	var currentKey string
	var descLines []string
	flushDesc := func() {
		if len(descLines) > 0 && parsed.Description == "" {
			parsed.Description = strings.TrimSpace(strings.Join(descLines, " "))
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		isIndented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if isIndented && currentKey == "description" {
			descLines = append(descLines, trimmed)
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		val = trimMatchingQuotes(val)
		currentKey = key
		switch key {
		case "name":
			parsed.Name = val
		case "license":
			parsed.License = val
		case "description":
			if val == ">" || val == ">-" || val == "|" || val == "|-" {
				descLines = descLines[:0]
			} else {
				parsed.Description = val
				descLines = descLines[:0]
			}
		}
	}
	flushDesc()
	return parsed
}

func trimMatchingQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func inspectSkillDirStats(skillDir string, initialMod time.Time) (fileCount int, hasScripts bool, hasRefs bool, sizeBytes int64, latestMod time.Time) {
	latestMod = initialMod
	if st, err := os.Stat(filepath.Join(skillDir, "scripts")); err == nil && st.IsDir() {
		hasScripts = true
	}
	if st, err := os.Stat(filepath.Join(skillDir, "references")); err == nil && st.IsDir() {
		hasRefs = true
	}

	_ = filepath.WalkDir(skillDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if path != skillDir && (strings.HasPrefix(base, ".") || base == "node_modules" || base == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		sizeBytes += info.Size()
		if info.ModTime().After(latestMod) {
			latestMod = info.ModTime()
		}
		rel, rErr := filepath.Rel(skillDir, path)
		if rErr == nil && rel != "SKILL.md" {
			fileCount++
		}
		return nil
	})
	return fileCount, hasScripts, hasRefs, sizeBytes, latestMod
}

func listRelativeSkillFiles(skillDir string, limit int) []string {
	var files []string
	_ = filepath.WalkDir(skillDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if path != skillDir && (strings.HasPrefix(base, ".") || base == "node_modules" || base == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, rErr := filepath.Rel(skillDir, path)
		if rErr != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if limit > 0 && len(files) >= limit {
			return fs.SkipAll
		}
		return nil
	})
	sort.Strings(files)
	return files
}

func resolveContainedSkillFile(skillDir, relPath string) (string, error) {
	cleanedInput := strings.TrimSpace(relPath)
	if cleanedInput == "" {
		return "", fmt.Errorf("path 不能为空")
	}
	if strings.ContainsRune(cleanedInput, 0) {
		return "", fmt.Errorf("非法路径：包含空字节")
	}
	if filepath.IsAbs(cleanedInput) || strings.HasPrefix(cleanedInput, "~") {
		return "", fmt.Errorf("仅允许使用 Skill 目录内的相对路径: %q", relPath)
	}
	cleanRel := filepath.Clean(cleanedInput)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("检测到越界路径穿越，已拒绝访问: %q", relPath)
	}

	rootReal, err := filepath.EvalSymlinks(skillDir)
	if err != nil {
		rootReal = filepath.Clean(skillDir)
	}
	candidate := filepath.Join(rootReal, cleanRel)

	targetReal, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("文件不存在: %s", relPath)
		}
		return "", fmt.Errorf("无法解析文件路径 %s: %w", relPath, err)
	}

	relToRoot, err := filepath.Rel(rootReal, targetReal)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) || filepath.IsAbs(relToRoot) {
		return "", fmt.Errorf("安全拦截：目标路径指向 Skill 目录外部（可能存在符号链接逃逸）")
	}

	info, err := os.Stat(targetReal)
	if err != nil {
		return "", fmt.Errorf("读取文件信息失败: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("目标路径是目录而非文件: %s", relPath)
	}
	return targetReal, nil
}

func readBoundedTextFile(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", err
	}
	truncated := false
	if int64(len(data)) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}

	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return "", fmt.Errorf("目标文件为二进制文件，不支持文本读取")
	}

	out := string(data)
	if truncated {
		out += fmt.Sprintf("\n…[文件内容已截断，仅展示前 %d KB]", maxBytes/1024)
	}
	return out, nil
}

func sliceLinesWithNumbers(content string, startLine, endLine int) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = len(lines)
	}
	if startLine > len(lines) {
		return fmt.Sprintf("(文件共 %d 行，起始行 %d 超出范围)", len(lines), startLine)
	}
	if endLine < startLine {
		endLine = startLine
	}
	var b strings.Builder
	for i := startLine; i <= endLine; i++ {
		b.WriteString(fmt.Sprintf("%4d | %s\n", i, lines[i-1]))
	}
	return strings.TrimRight(b.String(), "\n")
}

func copyDirSafe(srcDir, dstDir string) error {
	srcRoot, err := filepath.EvalSymlinks(srcDir)
	if err != nil {
		srcRoot = filepath.Clean(srcDir)
	}
	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil // never follow/copy symlinks during sync
		}
		dstPath := filepath.Join(dstDir, rel)
		if d.IsDir() {
			if rel != "." && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(dstPath, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()

		info, err := d.Info()
		mode := fs.FileMode(0o644)
		if err == nil {
			mode = info.Mode().Perm()
		}
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func expandHomeDir(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func resolveRealOrClean(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}
