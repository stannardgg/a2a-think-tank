package domain

import "time"

// Catalog source types.
const (
	CatalogSourceTypeBuiltin   = "builtin"
	CatalogSourceTypeRemoteURL = "remote_url"
	CatalogSourceTypeLocalFile = "local_file"
)

// Catalog entry auth schemes.
const (
	CatalogAuthSchemeNone         = "none"
	CatalogAuthSchemeBearer       = "bearer"
	CatalogAuthSchemeAPIKeyHeader = "api_key_header"
	CatalogAuthSchemeOAuth2       = "oauth2"
)

// Catalog entry health statuses.
const (
	CatalogHealthUnknown     = "unknown"
	CatalogHealthHealthy     = "healthy"
	CatalogHealthDegraded    = "degraded"
	CatalogHealthUnreachable = "unreachable"
)

// Catalog trust levels.
const (
	CatalogTrustVerified   = "verified"
	CatalogTrustCommunity  = "community"
	CatalogTrustUnverified = "unverified"
)

// Catalog install duplicate policies.
const (
	CatalogDuplicateReuse      = "reuse"
	CatalogDuplicateCreateCopy = "create_copy"
)

// BuiltinCatalogSourceID is the deterministic ID of the built-in curated catalog source.
const BuiltinCatalogSourceID = "catsrc_builtin"

// DefaultWorkspaceID is the single-tenant workspace used before multi-user workspaces exist.
const DefaultWorkspaceID = "ws_personal"

// CatalogManifest is the standard Catalog Manifest v1 payload returned by remote registries.
type CatalogManifest struct {
	SchemaVersion string                 `json:"schema_version"`
	CatalogName   string                 `json:"catalog_name"`
	UpdatedAt     string                 `json:"updated_at,omitempty"`
	Agents        []CatalogManifestAgent `json:"agents"`
}

// CatalogManifestAgent is a single remote A2A agent entry inside a Catalog Manifest v1.
type CatalogManifestAgent struct {
	Slug            string         `json:"slug"`
	Name            string         `json:"name"`
	Vendor          string         `json:"vendor,omitempty"`
	Category        string         `json:"category,omitempty"`
	Tags            []string       `json:"tags,omitempty"`
	Avatar          string         `json:"avatar,omitempty"`
	Summary         string         `json:"summary,omitempty"`
	EndpointURL     string         `json:"endpoint_url"`
	CardURL         string         `json:"card_url,omitempty"`
	AuthScheme      string         `json:"auth_scheme,omitempty"`
	AuthHint        string         `json:"auth_hint,omitempty"`
	Capabilities    []string       `json:"capabilities,omitempty"`
	Skills          []CatalogSkill `json:"skills,omitempty"`
	ProtocolVersion string         `json:"protocol_version,omitempty"`
	TrustLevel      string         `json:"trust_level,omitempty"`
}

// CatalogSkill is a catalog-level description of an A2A AgentSkill.
type CatalogSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Examples    []string `json:"examples,omitempty"`
}

// RemoteAgentCatalogSource is a user-managed or built-in catalog subscription source.
type RemoteAgentCatalogSource struct {
	ID                  string     `gorm:"primaryKey;type:text" json:"id"`
	WorkspaceID         string     `gorm:"type:text;not null;default:'ws_personal';index" json:"workspace_id"`
	Name                string     `gorm:"type:text;not null" json:"name"`
	SourceType          string     `gorm:"type:text;not null;default:'remote_url'" json:"source_type"`
	URL                 string     `gorm:"type:text" json:"url"`
	AuthHeaderEncrypted string     `gorm:"type:text" json:"-"`
	TrustLevel          string     `gorm:"type:text" json:"trust_level"`
	Enabled             bool       `gorm:"not null;default:true" json:"enabled"`
	SyncIntervalMinutes int        `gorm:"not null;default:60" json:"sync_interval_minutes"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	LastError           string     `gorm:"type:text" json:"last_error,omitempty"`
	CreatedBy           string     `gorm:"type:text;not null;default:'usr_local_owner'" json:"created_by"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`

	// Hydrated fields (never persisted).
	HasAuthHeader bool `gorm:"-" json:"has_auth_header"`
	EntryCount    int  `gorm:"-" json:"entry_count"`
}

// RemoteAgentCatalogEntry is one installable remote A2A agent in the catalog.
// Unique index on (workspace_id, source_id, slug).
type RemoteAgentCatalogEntry struct {
	ID               string     `gorm:"primaryKey;type:text" json:"id"`
	WorkspaceID      string     `gorm:"type:text;not null;default:'ws_personal';index;uniqueIndex:idx_catalog_entries_ws_source_slug" json:"workspace_id"`
	SourceID         string     `gorm:"type:text;not null;uniqueIndex:idx_catalog_entries_ws_source_slug" json:"source_id"`
	Slug             string     `gorm:"type:text;not null;uniqueIndex:idx_catalog_entries_ws_source_slug" json:"slug"`
	Name             string     `gorm:"type:text;not null" json:"name"`
	Vendor           string     `gorm:"type:text" json:"vendor"`
	Category         string     `gorm:"type:text;index" json:"category"`
	TagsJSON         string     `gorm:"type:text" json:"-"`
	Avatar           string     `gorm:"type:text" json:"avatar"`
	Summary          string     `gorm:"type:text" json:"summary"`
	EndpointURL      string     `gorm:"type:text" json:"endpoint_url"`
	CardURL          string     `gorm:"type:text" json:"card_url"`
	AuthScheme       string     `gorm:"type:text;not null;default:'none'" json:"auth_scheme"`
	AuthHint         string     `gorm:"type:text" json:"auth_hint"`
	CapabilitiesJSON string     `gorm:"type:text" json:"-"`
	SkillsJSON       string     `gorm:"type:text" json:"-"`
	ProtocolVersion  string     `gorm:"type:text" json:"protocol_version"`
	TrustLevel       string     `gorm:"type:text" json:"trust_level"`
	HealthStatus     string     `gorm:"type:text;not null;default:'unknown';index" json:"health_status"`
	LatencyMS        int64      `json:"latency_ms"`
	LastCheckedAt    *time.Time `json:"last_checked_at,omitempty"`
	AgentCardJSON    string     `gorm:"type:text" json:"agent_card_json,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`

	// Hydrated fields (never persisted).
	Tags             []string       `gorm:"-" json:"tags"`
	Capabilities     []string       `gorm:"-" json:"capabilities"`
	Skills           []CatalogSkill `gorm:"-" json:"skills"`
	InstalledAgentID string         `gorm:"-" json:"installed_agent_id,omitempty"`
}

// TableName returns the persisted SQLite table name for catalog sources.
func (RemoteAgentCatalogSource) TableName() string { return "remote_agent_catalog_sources" }

// TableName returns the persisted SQLite table name for catalog entries.
func (RemoteAgentCatalogEntry) TableName() string { return "remote_agent_catalog_entries" }

// CatalogEntryFilter narrows catalog entry listing.
type CatalogEntryFilter struct {
	WorkspaceID string
	Q           string
	Category    string
	Tag         string
	TrustLevel  string
	Health      string
	SourceID    string
	Limit       int
}

// CatalogProbeResult reports the outcome of probing an entry's remote AgentCard.
type CatalogProbeResult struct {
	EntryID         string   `json:"entry_id"`
	Healthy         bool     `json:"healthy"`
	HealthStatus    string   `json:"health_status"`
	LatencyMS       int64    `json:"latency_ms"`
	ProtocolVersion string   `json:"protocol_version,omitempty"`
	CardName        string   `json:"card_name,omitempty"`
	CardURL         string   `json:"card_url,omitempty"`
	Streaming       bool     `json:"streaming"`
	InputModes      []string `json:"input_modes,omitempty"`
	OutputModes     []string `json:"output_modes,omitempty"`
	Error           string   `json:"error,omitempty"`
	CheckedAt       string   `json:"checked_at"`
}

// CatalogSyncResult reports how many entries were synchronized from a source.
type CatalogSyncResult struct {
	SourceID   string `json:"source_id"`
	Synced     int    `json:"synced"`
	EntryCount int    `json:"entry_count"`
	SyncedAt   string `json:"synced_at"`
}

// CatalogInstallResult is returned by one-click install and quick connect.
type CatalogInstallResult struct {
	Agent                 *Agent                   `json:"agent"`
	Entry                 *RemoteAgentCatalogEntry `json:"entry,omitempty"`
	Reused                bool                     `json:"reused"`
	InstalledAgentID      string                   `json:"installed_agent_id"`
	AddedToConversationID string                   `json:"added_to_conversation_id,omitempty"`
}

// PublishCatalogResult is returned when publishing a hosted agent to a catalog source.
type PublishCatalogResult struct {
	Entry    *RemoteAgentCatalogEntry `json:"entry"`
	Manifest *CatalogManifest         `json:"manifest"`
}
