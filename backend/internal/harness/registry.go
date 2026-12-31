package harness

import (
	"strings"

	"github.com/cloudwego/eino/schema"
)

// Registry holds all built-in laptop operation tools grouped by capability.
type Registry struct {
	all   []*ToolSpec
	byKey map[string]*ToolSpec
}

// NewRegistry initializes the default macOS Agent Harness tool registry.
func NewRegistry() *Registry {
	var all []*ToolSpec
	all = append(all, shellTools()...)
	all = append(all, filesystemTools()...)
	all = append(all, macosTools()...)
	all = append(all, guiTools()...)
	all = append(all, a2aTools()...)
	all = append(all, qaTools()...)
	all = append(all, maintenanceTools()...)
	all = append(all, skillsTools()...)

	byKey := make(map[string]*ToolSpec, len(all))
	for _, t := range all {
		byKey[t.Name] = t
	}
	return &Registry{
		all:   all,
		byKey: byKey,
	}
}

// Get looks up a tool by name.
func (r *Registry) Get(name string) *ToolSpec {
	return r.byKey[name]
}

// FilterByGroups returns all ToolSpecs belonging to the specified tool groups.
func (r *Registry) FilterByGroups(groups []string) []*ToolSpec {
	allowed := make(map[ToolGroup]bool, len(groups))
	for _, g := range groups {
		allowed[ToolGroup(strings.ToLower(strings.TrimSpace(g)))] = true
	}
	var out []*ToolSpec
	for _, t := range r.all {
		if len(allowed) == 0 || allowed[t.Group] {
			out = append(out, t)
		}
	}
	return out
}

// EinoToolInfos converts filtered ToolSpecs into Eino schema.ToolInfo definitions.
func (r *Registry) EinoToolInfos(groups []string) []*schema.ToolInfo {
	specs := r.FilterByGroups(groups)
	infos := make([]*schema.ToolInfo, 0, len(specs))
	for _, s := range specs {
		infos = append(infos, s.ToEinoToolInfo())
	}
	return infos
}

// Catalog returns a UI-friendly summary of every registered tool.
func (r *Registry) Catalog() []ToolCatalogItem {
	items := make([]ToolCatalogItem, 0, len(r.all))
	for _, t := range r.all {
		items = append(items, ToolCatalogItem{
			Name:        t.Name,
			DisplayName: t.DisplayName,
			Group:       t.Group,
			BaseRisk:    t.BaseRisk,
			Description: t.Description,
		})
	}
	return items
}
