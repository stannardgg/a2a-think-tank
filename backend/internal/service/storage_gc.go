package service

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

const (
	storageGCPolicySettingKey = "storage_gc_policy"

	minGCIntervalMinutes        = 5
	maxGCIntervalMinutes        = 1440
	minUnboundAttachmentHours   = 1
	maxUnboundAttachmentHours   = 720
	minSandboxRetentionDays     = 1
	maxSandboxRetentionDays     = 365
	defaultOrphanTempMaxAge     = time.Hour
	forceOrphanTempMinSafetyAge = time.Minute
)

// StorageGCPolicy defines user-configurable retention windows and scheduling for storage GC.
type StorageGCPolicy struct {
	Enabled                    bool `json:"enabled"`
	IntervalMinutes            int  `json:"interval_minutes"`
	UnboundAttachmentMaxAgeHrs int  `json:"unbound_attachment_max_age_hours"`
	SandboxMaxAgeDays          int  `json:"sandbox_max_age_days"`
	CleanDeletedConvAttach     bool `json:"clean_deleted_conversation_attachments"`
	CleanOrphanTempFiles       bool `json:"clean_orphan_temp_files"`
}

// DefaultStorageGCPolicy returns safe, balanced cleanup defaults (1h cadence, 24h unbound uploads, 7d sandboxes).
func DefaultStorageGCPolicy() StorageGCPolicy {
	return StorageGCPolicy{
		Enabled:                    true,
		IntervalMinutes:            60,
		UnboundAttachmentMaxAgeHrs: 24,
		SandboxMaxAgeDays:          7,
		CleanDeletedConvAttach:     true,
		CleanOrphanTempFiles:       true,
	}
}

// Normalize clamps out-of-range values to safe defaults (used when reading persisted settings).
func (p StorageGCPolicy) Normalize() StorageGCPolicy {
	out := p
	if out.IntervalMinutes < minGCIntervalMinutes || out.IntervalMinutes > maxGCIntervalMinutes {
		out.IntervalMinutes = 60
	}
	if out.UnboundAttachmentMaxAgeHrs < minUnboundAttachmentHours || out.UnboundAttachmentMaxAgeHrs > maxUnboundAttachmentHours {
		out.UnboundAttachmentMaxAgeHrs = 24
	}
	if out.SandboxMaxAgeDays < minSandboxRetentionDays || out.SandboxMaxAgeDays > maxSandboxRetentionDays {
		out.SandboxMaxAgeDays = 7
	}
	return out
}

// Validate strictly validates user-submitted policy values before persisting.
func (p StorageGCPolicy) Validate() error {
	if p.IntervalMinutes < minGCIntervalMinutes || p.IntervalMinutes > maxGCIntervalMinutes {
		return domain.NewValidationError("定时清理间隔必须在 %d 至 %d 分钟之间", minGCIntervalMinutes, maxGCIntervalMinutes)
	}
	if p.UnboundAttachmentMaxAgeHrs < minUnboundAttachmentHours || p.UnboundAttachmentMaxAgeHrs > maxUnboundAttachmentHours {
		return domain.NewValidationError("未绑定附件保留时长必须在 %d 至 %d 小时之间", minUnboundAttachmentHours, maxUnboundAttachmentHours)
	}
	if p.SandboxMaxAgeDays < minSandboxRetentionDays || p.SandboxMaxAgeDays > maxSandboxRetentionDays {
		return domain.NewValidationError("QA 沙箱保留天数必须在 %d 至 %d 天之间", minSandboxRetentionDays, maxSandboxRetentionDays)
	}
	return nil
}

// StorageGCRunRequest configures an on-demand manual storage cleanup execution.
type StorageGCRunRequest struct {
	CleanUnboundAttachments     *bool `json:"clean_unbound_attachments,omitempty"`
	CleanDeletedConvAttachments *bool `json:"clean_deleted_conversation_attachments,omitempty"`
	CleanSandboxes              *bool `json:"clean_sandboxes,omitempty"`
	CleanOrphanTempFiles        *bool `json:"clean_orphan_temp_files,omitempty"`
	ForceAll                    bool  `json:"force_all,omitempty"`
	UnboundAttachmentMaxAgeHrs  *int  `json:"unbound_attachment_max_age_hours,omitempty"`
	SandboxMaxAgeDays           *int  `json:"sandbox_max_age_days,omitempty"`
}

// StorageUsageSummary reports current disk footprint of backend-managed storage directories.
type StorageUsageSummary struct {
	DataDir                string `json:"data_dir"`
	AttachmentsDir         string `json:"attachments_dir"`
	QASandboxesDir         string `json:"qa_sandboxes_dir"`
	DatabaseBytes          int64  `json:"database_bytes"`
	AttachmentsBytes       int64  `json:"attachments_bytes"`
	AttachmentsFileCount   int    `json:"attachments_file_count"`
	UnboundAttachmentCount int64  `json:"unbound_attachment_count"`
	DeletedConvAttachCount int64  `json:"deleted_conv_attachment_count"`
	SandboxesBytes         int64  `json:"sandboxes_bytes"`
	SandboxDirCount        int    `json:"sandbox_dir_count"`
	OrphanTempFileCount    int    `json:"orphan_temp_file_count"`
	TotalManagedBytes      int64  `json:"total_managed_bytes"`
}

// StorageGCStatus exposes active policy, live storage usage, and background scheduler state.
type StorageGCStatus struct {
	Policy    StorageGCPolicy     `json:"policy"`
	Usage     StorageUsageSummary `json:"usage"`
	LastRun   *StorageGCStats     `json:"last_run,omitempty"`
	LastError string              `json:"last_error,omitempty"`
	NextRunAt *time.Time          `json:"next_run_at,omitempty"`
	Running   bool                `json:"running"`
}

// StorageGCOptions controls orphan attachment and sandbox directory garbage collection.
type StorageGCOptions struct {
	// UnboundAttachmentMaxAge is how long an uploaded attachment may stay unbound before deletion.
	UnboundAttachmentMaxAge time.Duration
	// SandboxMaxAge is how long historical QA sandbox directories are retained.
	SandboxMaxAge time.Duration
	// OrphanTempMaxAge is how long stale .upload-* temp files are retained before deletion.
	OrphanTempMaxAge time.Duration
	// BatchLimit bounds rows processed per query batch.
	BatchLimit int

	// Optional fine-grained target toggles (nil defaults to true for backward compatibility).
	CleanUnboundAttachments     *bool
	CleanDeletedConvAttachments *bool
	CleanSandboxes              *bool
	CleanOrphanTempFiles        *bool

	// Force flags bypass retention age windows (while still honoring ProtectedSandboxIDs).
	ForceUnbound   bool
	ForceSandboxes bool

	// AttachmentsDir enables orphan .upload-* and empty date directory cleanup when set.
	AttachmentsDir string
	// ExtraSandboxDirs lists additional sandbox cache roots (e.g. temp thinktank_qa_sandboxes) to clean.
	ExtraSandboxDirs []string
	// ProtectedSandboxIDs lists currently-running QA run directory names to skip.
	ProtectedSandboxIDs map[string]bool
}

// DefaultStorageGCOptions returns conservative retention defaults (24h unbound uploads, 7d sandboxes).
func DefaultStorageGCOptions() StorageGCOptions {
	return StorageGCOptions{
		UnboundAttachmentMaxAge: 24 * time.Hour,
		SandboxMaxAge:           7 * 24 * time.Hour,
		OrphanTempMaxAge:        defaultOrphanTempMaxAge,
		BatchLimit:              200,
	}
}

// StorageGCStats reports what one garbage-collection pass reclaimed.
type StorageGCStats struct {
	UnboundAttachments     int       `json:"unbound_attachments"`
	DeletedConvAttachments int       `json:"deleted_conversation_attachments"`
	SandboxDirsRemoved     int       `json:"sandbox_dirs_removed"`
	OrphanTempFilesRemoved int       `json:"orphan_temp_files_removed"`
	EmptyDirsRemoved       int       `json:"empty_dirs_removed"`
	BytesFreed             int64     `json:"bytes_freed"`
	DurationMS             int64     `json:"duration_ms"`
	Trigger                string    `json:"trigger,omitempty"`
	RanAt                  time.Time `json:"ran_at"`
}

func boolOrDefault(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

// RunStorageGC removes orphaned attachment files/rows, stale QA sandbox directories,
// crashed upload temp files, and empty attachment date directories:
//  1. uploaded attachments never bound to a message (older than UnboundAttachmentMaxAge);
//  2. attachments referenced only by soft-deleted conversations;
//  3. qa_sandboxes/<run> history directories older than SandboxMaxAge (excluding active runs);
//  4. stale .upload-* temp files and empty date subdirectories under AttachmentsDir.
func RunStorageGC(
	ctx context.Context,
	attRepo domain.AttachmentRepository,
	storage domain.FileStorage,
	sandboxesDir string,
	opts StorageGCOptions,
) (StorageGCStats, error) {
	startedAt := time.Now()
	stats := StorageGCStats{RanAt: startedAt}

	if opts.BatchLimit <= 0 {
		opts.BatchLimit = 200
	}
	if !opts.ForceUnbound && opts.UnboundAttachmentMaxAge <= 0 {
		opts.UnboundAttachmentMaxAge = 24 * time.Hour
	}
	if !opts.ForceSandboxes && opts.SandboxMaxAge <= 0 {
		opts.SandboxMaxAge = 7 * 24 * time.Hour
	}
	if opts.OrphanTempMaxAge <= 0 {
		opts.OrphanTempMaxAge = defaultOrphanTempMaxAge
	}

	cleanUnbound := boolOrDefault(opts.CleanUnboundAttachments, true)
	cleanDeletedConv := boolOrDefault(opts.CleanDeletedConvAttachments, true)
	cleanSandboxes := boolOrDefault(opts.CleanSandboxes, true)
	cleanOrphanTemp := boolOrDefault(opts.CleanOrphanTempFiles, opts.AttachmentsDir != "")

	if attRepo != nil && (cleanUnbound || cleanDeletedConv) {
		purge := func(items []domain.Attachment) error {
			if len(items) == 0 {
				return nil
			}
			ids := make([]string, 0, len(items))
			for _, att := range items {
				if storage != nil && att.StorageKey != "" {
					if err := storage.Delete(ctx, att.StorageKey); err != nil {
						slog.Warn("storage gc: delete attachment failed", "storage_key", att.StorageKey, "error", err)
					}
				}
				stats.BytesFreed += att.SizeBytes
				ids = append(ids, att.ID)
			}
			return attRepo.DeleteByIDs(ctx, ids)
		}

		// 1. Unbound uploads older than the retention window.
		if cleanUnbound {
			cutoff := time.Now().Add(-opts.UnboundAttachmentMaxAge)
			if opts.ForceUnbound {
				cutoff = time.Now().Add(time.Second)
			}
			for {
				if ctx.Err() != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, ctx.Err()
				}
				items, err := attRepo.ListUnboundBefore(ctx, cutoff, opts.BatchLimit)
				if err != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, err
				}
				if len(items) == 0 {
					break
				}
				if err := purge(items); err != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, err
				}
				stats.UnboundAttachments += len(items)
				if len(items) < opts.BatchLimit {
					break
				}
			}
		}

		// 2. Attachments belonging to soft-deleted conversations.
		if cleanDeletedConv {
			for {
				if ctx.Err() != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, ctx.Err()
				}
				items, err := attRepo.ListOfDeletedConversations(ctx, opts.BatchLimit)
				if err != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, err
				}
				if len(items) == 0 {
					break
				}
				if err := purge(items); err != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, err
				}
				stats.DeletedConvAttachments += len(items)
				if len(items) < opts.BatchLimit {
					break
				}
			}
		}
	}

	// 3. Historical QA sandbox directories (primary + optional temp sandbox roots).
	if cleanSandboxes {
		roots := make([]string, 0, 1+len(opts.ExtraSandboxDirs))
		seenRoots := make(map[string]bool)
		addRoot := func(raw string) {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				return
			}
			dir := filepath.Clean(trimmed)
			if dir == "" || dir == "." || dir == string(filepath.Separator) || seenRoots[dir] {
				return
			}
			seenRoots[dir] = true
			roots = append(roots, dir)
		}
		addRoot(sandboxesDir)
		for _, extra := range opts.ExtraSandboxDirs {
			addRoot(extra)
		}

		cutoff := time.Now().Add(-opts.SandboxMaxAge)
		for _, dir := range roots {
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					stats.DurationMS = time.Since(startedAt).Milliseconds()
					return stats, ctx.Err()
				}
				if opts.ProtectedSandboxIDs[entry.Name()] {
					continue
				}
				info, infoErr := entry.Info()
				if infoErr != nil {
					continue
				}
				if !opts.ForceSandboxes && info.ModTime().After(cutoff) {
					continue
				}
				fullPath := filepath.Join(dir, entry.Name())
				var entryBytes int64
				if info.IsDir() {
					entryBytes = computeDirBytes(fullPath)
				} else {
					entryBytes = info.Size()
				}
				if rmErr := os.RemoveAll(fullPath); rmErr != nil {
					slog.Warn("storage gc: remove sandbox failed", "sandbox", entry.Name(), "error", rmErr)
					continue
				}
				stats.SandboxDirsRemoved++
				stats.BytesFreed += entryBytes
			}
		}
	}

	// 4. Stale .upload-* temp files and empty subdirectories inside AttachmentsDir.
	if cleanOrphanTemp {
		if attDir := filepath.Clean(opts.AttachmentsDir); attDir != "" && attDir != "." && attDir != string(filepath.Separator) {
			tempAge := opts.OrphanTempMaxAge
			if opts.ForceUnbound && tempAge > forceOrphanTempMinSafetyAge {
				tempAge = forceOrphanTempMinSafetyAge
			}
			tempCutoff := time.Now().Add(-tempAge)
			removedTemps, freedBytes, removedDirs := cleanAttachmentsDirArtifacts(ctx, attDir, tempCutoff)
			stats.OrphanTempFilesRemoved += removedTemps
			stats.BytesFreed += freedBytes
			stats.EmptyDirsRemoved += removedDirs
		}
	}

	stats.DurationMS = time.Since(startedAt).Milliseconds()
	return stats, nil
}

// StartStorageGCLoop runs RunStorageGC immediately and then once per interval until ctx is
// canceled. Kept for backward compatibility; prefer StorageGCService.StartLoop for dynamic policies.
func StartStorageGCLoop(
	ctx context.Context,
	attRepo domain.AttachmentRepository,
	storage domain.FileStorage,
	sandboxesDir string,
	interval time.Duration,
	opts StorageGCOptions,
) <-chan struct{} {
	done := make(chan struct{})
	if interval <= 0 {
		interval = time.Hour
	}
	go func() {
		defer close(done)
		runOnce := func() {
			stats, err := RunStorageGC(ctx, attRepo, storage, sandboxesDir, opts)
			if err != nil && ctx.Err() == nil {
				slog.Warn("storage gc warning", "error", err)
				return
			}
			logStorageGCStats("scheduled", stats)
		}
		runOnce()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
	return done
}

// StorageGCService manages persisted cleanup policies, disk footprint inspection,
// dynamic background scheduling, and safe on-demand manual garbage collection.
type StorageGCService struct {
	settingRepo      domain.SettingRepository
	attRepo          domain.AttachmentRepository
	storage          domain.FileStorage
	dataDir          string
	dbPath           string
	attachmentsDir   string
	sandboxesDir     string
	activeSandboxIDs func() map[string]bool

	runMu    sync.Mutex
	stateMu  sync.RWMutex
	running  bool
	lastRun  *StorageGCStats
	lastErr  string
	nextRun  *time.Time
	reloadCh chan struct{}
}

// NewStorageGCService wires a configurable StorageGCService for the given data paths.
func NewStorageGCService(
	settingRepo domain.SettingRepository,
	attRepo domain.AttachmentRepository,
	storage domain.FileStorage,
	dataDir, dbPath, attachmentsDir, sandboxesDir string,
	activeSandboxIDs func() map[string]bool,
) *StorageGCService {
	return &StorageGCService{
		settingRepo:      settingRepo,
		attRepo:          attRepo,
		storage:          storage,
		dataDir:          filepath.Clean(dataDir),
		dbPath:           dbPath,
		attachmentsDir:   filepath.Clean(attachmentsDir),
		sandboxesDir:     filepath.Clean(sandboxesDir),
		activeSandboxIDs: activeSandboxIDs,
		reloadCh:         make(chan struct{}, 1),
	}
}

// GetPolicy loads the persisted StorageGCPolicy or returns safe defaults.
func (s *StorageGCService) GetPolicy(ctx context.Context) StorageGCPolicy {
	def := DefaultStorageGCPolicy()
	if s == nil || s.settingRepo == nil {
		return def
	}
	all, err := s.settingRepo.GetAll(ctx)
	if err != nil {
		return def
	}
	raw := strings.TrimSpace(all[storageGCPolicySettingKey])
	if raw == "" {
		return def
	}
	// Seed defaults before unmarshaling so newly added boolean fields inherit safe defaults
	// if older stored JSON omitted them.
	parsed := def
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return def
	}
	return parsed.Normalize()
}

// UpdatePolicy validates and persists a StorageGCPolicy, immediately notifying the background loop.
func (s *StorageGCService) UpdatePolicy(ctx context.Context, in StorageGCPolicy) (StorageGCPolicy, error) {
	if err := in.Validate(); err != nil {
		return in, err
	}
	if s != nil && s.settingRepo != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return in, domain.NewInternalError(err)
		}
		if err := s.settingRepo.SetMany(ctx, map[string]string{
			storageGCPolicySettingKey: string(b),
		}); err != nil {
			return in, domain.NewInternalError(err)
		}
	}
	if s != nil {
		s.notifyReload()
	}
	return in, nil
}

// InspectUsage scans backend-managed storage directories and DB counts to report disk usage.
func (s *StorageGCService) InspectUsage(ctx context.Context) StorageUsageSummary {
	summary := StorageUsageSummary{
		DataDir:        s.dataDir,
		AttachmentsDir: s.attachmentsDir,
		QASandboxesDir: s.sandboxesDir,
	}
	if s == nil {
		return summary
	}

	// Database files (main + WAL + SHM).
	for _, p := range []string{s.dbPath, s.dbPath + "-wal", s.dbPath + "-shm"} {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			summary.DatabaseBytes += info.Size()
		}
	}

	// Attachments directory stats.
	if s.attachmentsDir != "" && s.attachmentsDir != "." {
		_ = filepath.WalkDir(s.attachmentsDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, statErr := d.Info(); statErr == nil {
				summary.AttachmentsBytes += info.Size()
			}
			if strings.HasPrefix(d.Name(), ".upload-") {
				summary.OrphanTempFileCount++
			} else {
				summary.AttachmentsFileCount++
			}
			return nil
		})
	}

	// QA sandboxes directory stats (primary DataDir/qa_sandboxes + fallback temp dir if distinct).
	seenSandboxRoots := make(map[string]bool)
	for _, root := range []string{s.sandboxesDir, s.tempSandboxesDir()} {
		cleanRoot := filepath.Clean(strings.TrimSpace(root))
		if cleanRoot == "" || cleanRoot == "." || cleanRoot == string(filepath.Separator) || seenSandboxRoots[cleanRoot] {
			continue
		}
		seenSandboxRoots[cleanRoot] = true
		if entries, err := os.ReadDir(cleanRoot); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					summary.SandboxDirCount++
				}
				summary.SandboxesBytes += computeDirBytes(filepath.Join(cleanRoot, entry.Name()))
			}
		}
	}

	// DB counts for reclaimable rows.
	if s.attRepo != nil {
		if cnt, err := s.attRepo.CountUnbound(ctx); err == nil {
			summary.UnboundAttachmentCount = cnt
		}
		if cnt, err := s.attRepo.CountOfDeletedConversations(ctx); err == nil {
			summary.DeletedConvAttachCount = cnt
		}
	}

	summary.TotalManagedBytes = summary.DatabaseBytes + summary.AttachmentsBytes + summary.SandboxesBytes
	return summary
}

// Status returns the combined policy, live storage usage, and last/next scheduled GC run metadata.
func (s *StorageGCService) Status(ctx context.Context) StorageGCStatus {
	policy := s.GetPolicy(ctx)
	usage := s.InspectUsage(ctx)

	s.stateMu.RLock()
	running := s.running
	lastErr := s.lastErr
	var lastRunCopy *StorageGCStats
	if s.lastRun != nil {
		cp := *s.lastRun
		lastRunCopy = &cp
	}
	var nextRunCopy *time.Time
	if policy.Enabled && s.nextRun != nil {
		cp := *s.nextRun
		nextRunCopy = &cp
	}
	s.stateMu.RUnlock()

	return StorageGCStatus{
		Policy:    policy,
		Usage:     usage,
		LastRun:   lastRunCopy,
		LastError: lastErr,
		NextRunAt: nextRunCopy,
		Running:   running,
	}
}

// RunNow executes a manual garbage-collection pass with optional per-call overrides.
func (s *StorageGCService) RunNow(ctx context.Context, req StorageGCRunRequest) (StorageGCStats, StorageUsageSummary, error) {
	if s == nil {
		return StorageGCStats{}, StorageUsageSummary{}, domain.NewInternalError(nil)
	}
	if req.UnboundAttachmentMaxAgeHrs != nil && (*req.UnboundAttachmentMaxAgeHrs < 0 || *req.UnboundAttachmentMaxAgeHrs > maxUnboundAttachmentHours) {
		return StorageGCStats{}, StorageUsageSummary{}, domain.NewValidationError(
			"未绑定附件保留时长必须在 0 至 %d 小时之间", maxUnboundAttachmentHours,
		)
	}
	if req.SandboxMaxAgeDays != nil && (*req.SandboxMaxAgeDays < 0 || *req.SandboxMaxAgeDays > maxSandboxRetentionDays) {
		return StorageGCStats{}, StorageUsageSummary{}, domain.NewValidationError(
			"QA 沙箱保留天数必须在 0 至 %d 天之间", maxSandboxRetentionDays,
		)
	}

	policy := s.GetPolicy(ctx)
	cleanUnbound := boolOrDefault(req.CleanUnboundAttachments, true)
	cleanDeleted := boolOrDefault(req.CleanDeletedConvAttachments, true)
	cleanSandboxes := boolOrDefault(req.CleanSandboxes, true)
	cleanTemp := boolOrDefault(req.CleanOrphanTempFiles, true)
	if !cleanUnbound && !cleanDeleted && !cleanSandboxes && !cleanTemp {
		return StorageGCStats{}, StorageUsageSummary{}, domain.NewValidationError("至少需要选择一项清理目标")
	}

	opts := s.optionsFromPolicy(policy)
	opts.CleanUnboundAttachments = &cleanUnbound
	opts.CleanDeletedConvAttachments = &cleanDeleted
	opts.CleanSandboxes = &cleanSandboxes
	opts.CleanOrphanTempFiles = &cleanTemp
	if tmpDir := s.tempSandboxesDir(); tmpDir != "" {
		opts.ExtraSandboxDirs = []string{tmpDir}
	}

	if req.ForceAll {
		opts.ForceUnbound = true
		opts.ForceSandboxes = true
	}
	if req.UnboundAttachmentMaxAgeHrs != nil {
		if *req.UnboundAttachmentMaxAgeHrs == 0 {
			opts.ForceUnbound = true
		} else {
			opts.ForceUnbound = false
			opts.UnboundAttachmentMaxAge = time.Duration(*req.UnboundAttachmentMaxAgeHrs) * time.Hour
		}
	}
	if req.SandboxMaxAgeDays != nil {
		if *req.SandboxMaxAgeDays == 0 {
			opts.ForceSandboxes = true
		} else {
			opts.ForceSandboxes = false
			opts.SandboxMaxAge = time.Duration(*req.SandboxMaxAgeDays) * 24 * time.Hour
		}
	}

	stats, err := s.executeSerialized(ctx, "manual", opts)
	usage := s.InspectUsage(ctx)
	return stats, usage, err
}

// StartLoop launches the dynamic background GC scheduler, re-reading persisted policies on
// every tick and immediately rescheduling whenever UpdatePolicy is called.
func (s *StorageGCService) StartLoop(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)

		if initial := s.GetPolicy(ctx); initial.Enabled {
			if _, err := s.executeSerialized(ctx, "startup", s.optionsFromPolicy(initial)); err != nil && ctx.Err() == nil {
				slog.Warn("storage gc startup pass failed", "error", err)
			}
		}

		for {
			policy := s.GetPolicy(ctx)
			if !policy.Enabled {
				s.setNextRun(nil)
				select {
				case <-ctx.Done():
					return
				case <-s.reloadCh:
					continue
				}
			}

			interval := time.Duration(policy.IntervalMinutes) * time.Minute
			next := time.Now().Add(interval)
			s.setNextRun(&next)

			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				s.setNextRun(nil)
				return
			case <-s.reloadCh:
				timer.Stop()
				continue
			case <-timer.C:
				current := s.GetPolicy(ctx)
				if !current.Enabled {
					continue
				}
				if _, err := s.executeSerialized(ctx, "scheduled", s.optionsFromPolicy(current)); err != nil && ctx.Err() == nil {
					slog.Warn("storage gc scheduled pass failed", "error", err)
				}
			}
		}
	}()
	return done
}

// RunSandboxCacheCleanup executes a serialized sandbox cache cleanup pass tailored to a
// scheduled agent task or maintenance tool invocation while protecting active QA runs.
func (s *StorageGCService) RunSandboxCacheCleanup(
	ctx context.Context,
	trigger string,
	rawCfg domain.SandboxCleanupTaskConfig,
) (StorageGCStats, StorageUsageSummary, error) {
	if s == nil {
		return StorageGCStats{}, StorageUsageSummary{}, domain.NewInternalError(nil)
	}
	cfg := rawCfg.Normalize()
	cleanSandboxes := true
	cleanOrphanTemp := cfg.CleanOrphanTempFiles
	cleanUnbound := cfg.CleanUnboundAttachments
	cleanDeleted := cfg.CleanDeletedConvAttachments

	var protected map[string]bool
	if s.activeSandboxIDs != nil {
		protected = s.activeSandboxIDs()
	}

	opts := StorageGCOptions{
		UnboundAttachmentMaxAge:     time.Duration(cfg.UnboundAttachmentMaxAgeHrs) * time.Hour,
		SandboxMaxAge:               time.Duration(cfg.SandboxMaxAgeHours) * time.Hour,
		OrphanTempMaxAge:            defaultOrphanTempMaxAge,
		BatchLimit:                  200,
		CleanUnboundAttachments:     &cleanUnbound,
		CleanDeletedConvAttachments: &cleanDeleted,
		CleanSandboxes:              &cleanSandboxes,
		CleanOrphanTempFiles:        &cleanOrphanTemp,
		ForceSandboxes:              cfg.ForceAll || cfg.SandboxMaxAgeHours == 0,
		ForceUnbound:                cfg.ForceAll,
		AttachmentsDir:              s.attachmentsDir,
		ProtectedSandboxIDs:         protected,
	}
	if cfg.CleanTempSandboxes {
		if tmpDir := s.tempSandboxesDir(); tmpDir != "" {
			opts.ExtraSandboxDirs = []string{tmpDir}
		}
	}
	if strings.TrimSpace(trigger) == "" {
		trigger = "scheduled_agent"
	}

	stats, err := s.executeSerialized(ctx, trigger, opts)
	usage := s.InspectUsage(ctx)
	return stats, usage, err
}

// ActiveSandboxCount returns how many active QA sandbox runs are currently protected from cleanup.
func (s *StorageGCService) ActiveSandboxCount() int {
	if s == nil || s.activeSandboxIDs == nil {
		return 0
	}
	return len(s.activeSandboxIDs())
}

func (s *StorageGCService) tempSandboxesDir() string {
	tmp := filepath.Clean(filepath.Join(os.TempDir(), "thinktank_qa_sandboxes"))
	if tmp == "" || tmp == "." || tmp == s.sandboxesDir {
		return ""
	}
	return tmp
}

func (s *StorageGCService) optionsFromPolicy(p StorageGCPolicy) StorageGCOptions {
	cleanUnbound := true
	cleanDeleted := p.CleanDeletedConvAttach
	cleanSandboxes := true
	cleanTemp := p.CleanOrphanTempFiles
	var protected map[string]bool
	if s.activeSandboxIDs != nil {
		protected = s.activeSandboxIDs()
	}
	var extraDirs []string
	if tmpDir := s.tempSandboxesDir(); tmpDir != "" {
		extraDirs = []string{tmpDir}
	}
	return StorageGCOptions{
		UnboundAttachmentMaxAge:     time.Duration(p.UnboundAttachmentMaxAgeHrs) * time.Hour,
		SandboxMaxAge:               time.Duration(p.SandboxMaxAgeDays) * 24 * time.Hour,
		OrphanTempMaxAge:            defaultOrphanTempMaxAge,
		BatchLimit:                  200,
		CleanUnboundAttachments:     &cleanUnbound,
		CleanDeletedConvAttachments: &cleanDeleted,
		CleanSandboxes:              &cleanSandboxes,
		CleanOrphanTempFiles:        &cleanTemp,
		AttachmentsDir:              s.attachmentsDir,
		ExtraSandboxDirs:            extraDirs,
		ProtectedSandboxIDs:         protected,
	}
}

func (s *StorageGCService) executeSerialized(ctx context.Context, trigger string, opts StorageGCOptions) (StorageGCStats, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	if opts.ProtectedSandboxIDs == nil && s.activeSandboxIDs != nil {
		opts.ProtectedSandboxIDs = s.activeSandboxIDs()
	}

	s.stateMu.Lock()
	s.running = true
	s.stateMu.Unlock()

	stats, err := RunStorageGC(ctx, s.attRepo, s.storage, s.sandboxesDir, opts)
	stats.Trigger = trigger

	s.stateMu.Lock()
	s.running = false
	if err != nil {
		s.lastErr = err.Error()
	} else {
		cp := stats
		s.lastRun = &cp
		s.lastErr = ""
	}
	s.stateMu.Unlock()

	if err == nil {
		logStorageGCStats(trigger, stats)
	}
	return stats, err
}

func (s *StorageGCService) setNextRun(t *time.Time) {
	s.stateMu.Lock()
	s.nextRun = t
	s.stateMu.Unlock()
}

func (s *StorageGCService) notifyReload() {
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}
}

func logStorageGCStats(trigger string, stats StorageGCStats) {
	if stats.UnboundAttachments > 0 || stats.DeletedConvAttachments > 0 ||
		stats.SandboxDirsRemoved > 0 || stats.OrphanTempFilesRemoved > 0 || stats.EmptyDirsRemoved > 0 {
		slog.Info("storage gc completed",
			"trigger", trigger,
			"unbound_attachments", stats.UnboundAttachments,
			"deleted_conv_attachments", stats.DeletedConvAttachments,
			"sandbox_dirs", stats.SandboxDirsRemoved,
			"orphan_temp_files", stats.OrphanTempFilesRemoved,
			"empty_dirs", stats.EmptyDirsRemoved,
			"bytes_freed", stats.BytesFreed,
			"duration_ms", stats.DurationMS,
		)
	}
}

func computeDirBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func cleanAttachmentsDirArtifacts(ctx context.Context, root string, tempCutoff time.Time) (removedFiles int, bytesFreed int64, removedDirs int) {
	var subDirs []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root {
				subDirs = append(subDirs, path)
			}
			return nil
		}
		if !strings.HasPrefix(d.Name(), ".upload-") {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.ModTime().After(tempCutoff) {
			return nil
		}
		if rmErr := os.Remove(path); rmErr == nil {
			removedFiles++
			bytesFreed += info.Size()
		}
		return nil
	})

	// Remove empty subdirectories bottom-up (deepest paths first), never removing root itself.
	sort.Slice(subDirs, func(i, j int) bool {
		return len(subDirs[i]) > len(subDirs[j])
	})
	for _, dir := range subDirs {
		if ctx.Err() != nil {
			break
		}
		entries, err := os.ReadDir(dir)
		if err == nil && len(entries) == 0 {
			if rmErr := os.Remove(dir); rmErr == nil {
				removedDirs++
			}
		}
	}
	return removedFiles, bytesFreed, removedDirs
}
