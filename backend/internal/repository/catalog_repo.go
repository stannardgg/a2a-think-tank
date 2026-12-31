package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// CatalogRepo implements domain.CatalogRepository using GORM + SQLite.
type CatalogRepo struct {
	db *gorm.DB
}

func NewCatalogRepo(db *gorm.DB) *CatalogRepo {
	return &CatalogRepo{db: db}
}

func (r *CatalogRepo) CreateSource(ctx context.Context, src *domain.RemoteAgentCatalogSource) error {
	now := time.Now()
	if src.ID == "" {
		src.ID = domain.NewID("catsrc_")
	}
	if strings.TrimSpace(src.WorkspaceID) == "" {
		src.WorkspaceID = domain.DefaultWorkspaceID
	}
	if src.CreatedAt.IsZero() {
		src.CreatedAt = now
	}
	src.UpdatedAt = now
	return r.db.WithContext(ctx).Create(src).Error
}

func (r *CatalogRepo) UpdateSource(ctx context.Context, src *domain.RemoteAgentCatalogSource) error {
	src.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(src).Error
}

func (r *CatalogRepo) GetSourceByID(ctx context.Context, id string) (*domain.RemoteAgentCatalogSource, error) {
	var src domain.RemoteAgentCatalogSource
	err := r.db.WithContext(ctx).First(&src, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &src, nil
}

func (r *CatalogRepo) ListSources(ctx context.Context, workspaceID string) ([]domain.RemoteAgentCatalogSource, error) {
	q := r.db.WithContext(ctx).Model(&domain.RemoteAgentCatalogSource{})
	if ws := strings.TrimSpace(workspaceID); ws != "" {
		q = q.Where("workspace_id = ?", ws)
	}
	var sources []domain.RemoteAgentCatalogSource
	if err := q.Order("created_at ASC, id ASC").Find(&sources).Error; err != nil {
		return nil, err
	}
	return sources, nil
}

func (r *CatalogRepo) DeleteSource(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_id = ?", id).Delete(&domain.RemoteAgentCatalogEntry{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&domain.RemoteAgentCatalogSource{}, "id = ?", id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (r *CatalogRepo) CountEntriesBySource(ctx context.Context, sourceID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&domain.RemoteAgentCatalogEntry{}).
		Where("source_id = ?", sourceID).
		Count(&count).Error
	return count, err
}

// UpsertEntries inserts new entries and updates existing ones keyed by (workspace_id, source_id, slug).
// Health observations are preserved unless an entry's endpoint URL changed.
func (r *CatalogRepo) UpsertEntries(ctx context.Context, entries []*domain.RemoteAgentCatalogEntry) (int, int, error) {
	created, updated := 0, 0
	if len(entries) == 0 {
		return 0, 0, nil
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, e := range entries {
			now := time.Now()
			if strings.TrimSpace(e.WorkspaceID) == "" {
				e.WorkspaceID = domain.DefaultWorkspaceID
			}
			if e.HealthStatus == "" {
				e.HealthStatus = domain.CatalogHealthUnknown
			}
			if e.AuthScheme == "" {
				e.AuthScheme = domain.CatalogAuthSchemeNone
			}
			var existing domain.RemoteAgentCatalogEntry
			err := tx.Where(
				"workspace_id = ? AND source_id = ? AND slug = ?",
				e.WorkspaceID, e.SourceID, e.Slug,
			).First(&existing).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if e.ID == "" {
					e.ID = domain.NewID("cat_")
				}
				if e.CreatedAt.IsZero() {
					e.CreatedAt = now
				}
				e.UpdatedAt = now
				if err := tx.Create(e).Error; err != nil {
					return err
				}
				created++
				continue
			}
			if err != nil {
				return err
			}

			e.ID = existing.ID
			e.CreatedAt = existing.CreatedAt
			e.UpdatedAt = now
			health := existing.HealthStatus
			latency := existing.LatencyMS
			checkedAt := existing.LastCheckedAt
			cardJSON := existing.AgentCardJSON
			if strings.TrimRight(existing.EndpointURL, "/") != strings.TrimRight(e.EndpointURL, "/") {
				health = domain.CatalogHealthUnknown
				latency = 0
				checkedAt = nil
				cardJSON = ""
			}
			updates := map[string]any{
				"name":              e.Name,
				"vendor":            e.Vendor,
				"category":          e.Category,
				"tags_json":         e.TagsJSON,
				"avatar":            e.Avatar,
				"summary":           e.Summary,
				"endpoint_url":      e.EndpointURL,
				"card_url":          e.CardURL,
				"auth_scheme":       e.AuthScheme,
				"auth_hint":         e.AuthHint,
				"capabilities_json": e.CapabilitiesJSON,
				"skills_json":       e.SkillsJSON,
				"protocol_version":  e.ProtocolVersion,
				"trust_level":       e.TrustLevel,
				"health_status":     health,
				"latency_ms":        latency,
				"last_checked_at":   checkedAt,
				"agent_card_json":   cardJSON,
				"updated_at":        now,
			}
			if err := tx.Model(&domain.RemoteAgentCatalogEntry{}).
				Where("id = ?", existing.ID).
				Updates(updates).Error; err != nil {
				return err
			}
			e.HealthStatus = health
			e.LatencyMS = latency
			e.LastCheckedAt = checkedAt
			e.AgentCardJSON = cardJSON
			updated++
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return created, updated, nil
}

func (r *CatalogRepo) ListEntries(ctx context.Context, filter domain.CatalogEntryFilter) ([]domain.RemoteAgentCatalogEntry, error) {
	q := r.db.WithContext(ctx).Model(&domain.RemoteAgentCatalogEntry{})
	if ws := strings.TrimSpace(filter.WorkspaceID); ws != "" {
		q = q.Where("workspace_id = ?", ws)
	}
	if src := strings.TrimSpace(filter.SourceID); src != "" {
		q = q.Where("source_id = ?", src)
	}
	if cat := strings.TrimSpace(filter.Category); cat != "" {
		q = q.Where("LOWER(category) = ?", strings.ToLower(cat))
	}
	if trust := strings.TrimSpace(filter.TrustLevel); trust != "" {
		q = q.Where("trust_level = ?", trust)
	}
	if health := strings.TrimSpace(filter.Health); health != "" {
		q = q.Where("health_status = ?", health)
	}
	if keyword := strings.ToLower(strings.TrimSpace(filter.Q)); keyword != "" {
		like := "%" + escapeLikePattern(keyword) + "%"
		q = q.Where(
			`(LOWER(name) LIKE ? ESCAPE '\' OR LOWER(slug) LIKE ? ESCAPE '\' OR LOWER(vendor) LIKE ? ESCAPE '\' OR LOWER(summary) LIKE ? ESCAPE '\' OR LOWER(category) LIKE ? ESCAPE '\' OR LOWER(tags_json) LIKE ? ESCAPE '\' OR LOWER(auth_hint) LIKE ? ESCAPE '\')`,
			like, like, like, like, like, like, like,
		)
	}
	var rows []domain.RemoteAgentCatalogEntry
	if err := q.Order("name COLLATE NOCASE ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	tag := strings.ToLower(strings.TrimSpace(filter.Tag))
	out := make([]domain.RemoteAgentCatalogEntry, 0, len(rows))
	for i := range rows {
		hydrateCatalogEntry(&rows[i])
		if tag != "" && !entryHasTag(rows[i].Tags, tag) {
			continue
		}
		out = append(out, rows[i])
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *CatalogRepo) GetEntryByID(ctx context.Context, id string) (*domain.RemoteAgentCatalogEntry, error) {
	var entry domain.RemoteAgentCatalogEntry
	err := r.db.WithContext(ctx).First(&entry, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hydrateCatalogEntry(&entry)
	return &entry, nil
}

func (r *CatalogRepo) GetEntryBySourceSlug(ctx context.Context, workspaceID, sourceID, slug string) (*domain.RemoteAgentCatalogEntry, error) {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = domain.DefaultWorkspaceID
	}
	var entry domain.RemoteAgentCatalogEntry
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND source_id = ? AND slug = ?", workspaceID, sourceID, slug).
		First(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hydrateCatalogEntry(&entry)
	return &entry, nil
}

func (r *CatalogRepo) UpdateEntryProbe(ctx context.Context, id, healthStatus string, latencyMS int64, checkedAt time.Time, protocolVersion, cardURL, agentCardJSON string) error {
	updates := map[string]any{
		"health_status":   healthStatus,
		"latency_ms":      latencyMS,
		"last_checked_at": checkedAt,
		"updated_at":      time.Now(),
	}
	if strings.TrimSpace(protocolVersion) != "" {
		updates["protocol_version"] = strings.TrimSpace(protocolVersion)
	}
	if strings.TrimSpace(cardURL) != "" {
		updates["card_url"] = strings.TrimSpace(cardURL)
	}
	if strings.TrimSpace(agentCardJSON) != "" {
		updates["agent_card_json"] = agentCardJSON
	}
	res := r.db.WithContext(ctx).
		Model(&domain.RemoteAgentCatalogEntry{}).
		Where("id = ?", id).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *CatalogRepo) DeleteEntriesBySource(ctx context.Context, sourceID string) (int64, error) {
	res := r.db.WithContext(ctx).Where("source_id = ?", sourceID).Delete(&domain.RemoteAgentCatalogEntry{})
	return res.RowsAffected, res.Error
}

// hydrateCatalogEntry decodes JSON columns into their typed hydrated fields.
func hydrateCatalogEntry(e *domain.RemoteAgentCatalogEntry) {
	e.Tags = decodeStringSlice(e.TagsJSON)
	e.Capabilities = decodeStringSlice(e.CapabilitiesJSON)
	e.Skills = decodeCatalogSkills(e.SkillsJSON)
}

func decodeStringSlice(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func decodeCatalogSkills(raw string) []domain.CatalogSkill {
	out := []domain.CatalogSkill{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []domain.CatalogSkill{}
	}
	return out
}

func entryHasTag(tags []string, lowerTag string) bool {
	for _, t := range tags {
		if strings.ToLower(strings.TrimSpace(t)) == lowerTag {
			return true
		}
	}
	return false
}

func escapeLikePattern(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}
