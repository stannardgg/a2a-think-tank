package service

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// StorageGCOptions controls orphan attachment and sandbox directory garbage collection.
type StorageGCOptions struct {
	// UnboundAttachmentMaxAge is how long an uploaded attachment may stay unbound before deletion.
	UnboundAttachmentMaxAge time.Duration
	// SandboxMaxAge is how long historical QA sandbox directories are retained.
	SandboxMaxAge time.Duration
	// BatchLimit bounds rows processed per query batch.
	BatchLimit int
}

// DefaultStorageGCOptions returns conservative retention defaults (24h unbound uploads, 7d sandboxes).
func DefaultStorageGCOptions() StorageGCOptions {
	return StorageGCOptions{
		UnboundAttachmentMaxAge: 24 * time.Hour,
		SandboxMaxAge:           7 * 24 * time.Hour,
		BatchLimit:              200,
	}
}

// StorageGCStats reports what one garbage-collection pass reclaimed.
type StorageGCStats struct {
	UnboundAttachments     int   `json:"unbound_attachments"`
	DeletedConvAttachments int   `json:"deleted_conversation_attachments"`
	SandboxDirsRemoved     int   `json:"sandbox_dirs_removed"`
	BytesFreed             int64 `json:"bytes_freed"`
}

// RunStorageGC removes orphaned attachment files/rows and stale QA sandbox directories:
//  1. uploaded attachments never bound to a message (older than UnboundAttachmentMaxAge);
//  2. attachments referenced only by soft-deleted conversations;
//  3. qa_sandboxes/<run> history directories older than SandboxMaxAge.
func RunStorageGC(
	ctx context.Context,
	attRepo domain.AttachmentRepository,
	storage domain.FileStorage,
	sandboxesDir string,
	opts StorageGCOptions,
) (StorageGCStats, error) {
	var stats StorageGCStats
	if opts.BatchLimit <= 0 {
		opts.BatchLimit = 200
	}
	if opts.UnboundAttachmentMaxAge <= 0 {
		opts.UnboundAttachmentMaxAge = 24 * time.Hour
	}
	if opts.SandboxMaxAge <= 0 {
		opts.SandboxMaxAge = 7 * 24 * time.Hour
	}

	if attRepo != nil {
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
		cutoff := time.Now().Add(-opts.UnboundAttachmentMaxAge)
		for {
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			items, err := attRepo.ListUnboundBefore(ctx, cutoff, opts.BatchLimit)
			if err != nil {
				return stats, err
			}
			if len(items) == 0 {
				break
			}
			if err := purge(items); err != nil {
				return stats, err
			}
			stats.UnboundAttachments += len(items)
			if len(items) < opts.BatchLimit {
				break
			}
		}

		// 2. Attachments belonging to soft-deleted conversations.
		for {
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			items, err := attRepo.ListOfDeletedConversations(ctx, opts.BatchLimit)
			if err != nil {
				return stats, err
			}
			if len(items) == 0 {
				break
			}
			if err := purge(items); err != nil {
				return stats, err
			}
			stats.DeletedConvAttachments += len(items)
			if len(items) < opts.BatchLimit {
				break
			}
		}
	}

	// 3. Historical QA sandbox directories.
	if dir := filepath.Clean(sandboxesDir); dir != "" && dir != "." && dir != string(filepath.Separator) {
		entries, err := os.ReadDir(dir)
		if err == nil {
			cutoff := time.Now().Add(-opts.SandboxMaxAge)
			for _, entry := range entries {
				if ctx.Err() != nil {
					return stats, ctx.Err()
				}
				info, infoErr := entry.Info()
				if infoErr != nil || !info.IsDir() {
					continue
				}
				if info.ModTime().After(cutoff) {
					continue
				}
				if rmErr := os.RemoveAll(filepath.Join(dir, entry.Name())); rmErr != nil {
					slog.Warn("storage gc: remove sandbox failed", "sandbox", entry.Name(), "error", rmErr)
					continue
				}
				stats.SandboxDirsRemoved++
			}
		}
	}

	return stats, nil
}

// StartStorageGCLoop runs RunStorageGC immediately and then once per interval until ctx is
// canceled. The returned channel is closed when the loop goroutine exits.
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
			if stats.UnboundAttachments > 0 || stats.DeletedConvAttachments > 0 || stats.SandboxDirsRemoved > 0 {
				slog.Info("storage gc completed",
					"unbound_attachments", stats.UnboundAttachments,
					"deleted_conv_attachments", stats.DeletedConvAttachments,
					"sandbox_dirs", stats.SandboxDirsRemoved,
					"bytes_freed", stats.BytesFreed)
			}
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
