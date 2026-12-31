package domain

import "time"

// GlobalSkill describes a globally installed SKILL.md skill package discovered from disk.
type GlobalSkill struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	DirPath     string    `json:"dir_path"`
	SkillMDPath string    `json:"skill_md_path"`
	License     string    `json:"license,omitempty"`
	FileCount   int       `json:"file_count"`
	HasScripts  bool      `json:"has_scripts"`
	HasRefs     bool      `json:"has_references"`
	SizeBytes   int64     `json:"size_bytes"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// GlobalSkillDetail contains full SKILL.md contents and relative file listing for inspection/loading.
type GlobalSkillDetail struct {
	GlobalSkill
	Content string   `json:"content"`
	Files   []string `json:"files"`
}

// GlobalSkillsSyncResult summarizes importing skills from a source directory (e.g. Antigravity).
type GlobalSkillsSyncResult struct {
	SourceDir string   `json:"source_dir"`
	TargetDir string   `json:"target_dir"`
	Imported  []string `json:"imported"`
	Skipped   []string `json:"skipped"`
	Excluded  []string `json:"excluded"`
	Total     int      `json:"total"`
}
