package repository

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestMessageSearchUsesFTSAndFallsBackForShortTokens(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "fts.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = CloseSQLite(db) }()

	ctx := context.Background()
	convRepo := NewConversationRepo(db)
	msgRepo := NewMessageRepo(db)

	conv := &domain.Conversation{ID: "conv_fts", Type: domain.ConversationTypeDirect, Title: "FTS 测试", GroupMode: domain.GroupModeBroadcast}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	seed := []*domain.Message{
		{
			ID:             "msg_fts_1",
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      `[{"kind":"text","text":"我们讨论过 PostgreSQL 数据库索引优化方案"}]`,
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      time.Now().Add(-2 * time.Minute),
		},
		{
			ID:             "msg_fts_2",
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeAgent,
			PartsJSON:      `[{"kind":"text","text":"SQLite WAL 模式下读写并发表现良好"}]`,
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      time.Now().Add(-time.Minute),
		},
		{
			ID:             "msg_fts_3",
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      `[{"kind":"file","file":{"name":"report_attachment.pdf","mimeType":"application/pdf","uri":"attachment://att_x"}}]`,
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      time.Now(),
		},
	}
	for _, m := range seed {
		if err := msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("create message %s: %v", m.ID, err)
		}
	}

	// 3+ rune CJK token: qualifies for the trigram FTS index.
	hits, total, err := msgRepo.Search(ctx, "数据库", "", 10, 0)
	if err != nil {
		t.Fatalf("search 数据库: %v", err)
	}
	if len(hits) != 1 || total != 1 || hits[0].MessageID != "msg_fts_1" {
		t.Fatalf("expected 1 hit for 数据库, got hits=%d total=%d %+v", len(hits), total, hits)
	}

	// Multi-token ASCII query.
	hits, total, err = msgRepo.Search(ctx, "SQLite WAL", "", 10, 0)
	if err != nil {
		t.Fatalf("search SQLite WAL: %v", err)
	}
	if len(hits) != 1 || total != 1 || hits[0].MessageID != "msg_fts_2" {
		t.Fatalf("expected 1 hit for SQLite WAL, got hits=%d total=%d %+v", len(hits), total, hits)
	}

	// 2-rune token is shorter than a trigram: LIKE fallback must still match.
	hits, total, err = msgRepo.Search(ctx, "数据", "", 10, 0)
	if err != nil {
		t.Fatalf("search 数据: %v", err)
	}
	if len(hits) != 1 || total != 1 || hits[0].MessageID != "msg_fts_1" {
		t.Fatalf("expected LIKE fallback hit for 数据, got hits=%d total=%d", len(hits), total)
	}

	// Soft-deleting the conversation must hide results and purge FTS postings.
	if err := convRepo.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("delete conv: %v", err)
	}
	hits, total, err = msgRepo.Search(ctx, "数据库", "", 10, 0)
	if err != nil {
		t.Fatalf("search after delete: %v", err)
	}
	if total != 0 || len(hits) != 0 {
		t.Fatalf("expected no hits after soft delete, got total=%d", total)
	}
	if FTSAvailable() {
		var orphans int64
		if err := db.Model(&domain.Message{}).
			Where("1 = 1").
			Count(&orphans).Error; err != nil {
			t.Fatalf("count messages: %v", err)
		}
		var ftsRows int64
		if err := db.Raw("SELECT COUNT(*) FROM messages_fts WHERE conversation_id = ?", conv.ID).Scan(&ftsRows).Error; err != nil {
			t.Fatalf("count fts rows: %v", err)
		}
		if ftsRows != 0 {
			t.Fatalf("expected messages_fts postings for deleted conversation to be purged, got %d", ftsRows)
		}
	}
}

func TestBackfillMarksPureAttachmentMessagesIndexedOnce(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "backfill.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = CloseSQLite(db) }()

	ctx := context.Background()
	convRepo := NewConversationRepo(db)
	conv := &domain.Conversation{ID: "conv_bf", Type: domain.ConversationTypeDirect, Title: "backfill", GroupMode: domain.GroupModeBroadcast}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}

	// Simulate legacy rows that predate the search index version column.
	now := time.Now()
	legacy := []struct {
		id        string
		partsJSON string
	}{
		{"msg_legacy_text", `[{"kind":"text","text":"历史消息需要回填索引"}]`},
		{"msg_legacy_file", `[{"kind":"file","file":{"name":"only.pdf","mimeType":"application/pdf","uri":"attachment://att_y"}}]`},
	}
	for _, row := range legacy {
		if err := db.Exec(
			`INSERT INTO messages (id, conversation_id, sender_type, parts_json, search_text, search_index_version, status, created_at)
			 VALUES (?, ?, 'user', ?, '', 0, 'completed', ?)`,
			row.id, conv.ID, row.partsJSON, now,
		).Error; err != nil {
			t.Fatalf("insert legacy row: %v", err)
		}
	}

	if err := backfillMessageSearchIndex(db); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	var rows []struct {
		ID                 string
		SearchText         string
		SearchIndexVersion int
	}
	if err := db.Model(&domain.Message{}).
		Select("id, search_text, search_index_version").
		Where("id IN ?", []string{"msg_legacy_text", "msg_legacy_file"}).
		Find(&rows).Error; err != nil {
		t.Fatalf("load backfilled rows: %v", err)
	}
	for _, row := range rows {
		if row.SearchIndexVersion != domain.MessageSearchIndexVersion {
			t.Fatalf("row %s not stamped with index version: %d", row.ID, row.SearchIndexVersion)
		}
		// File parts contribute their filename to search_text; the key property
		// is that the row is stamped once and never rescanned, even if its
		// extracted text were empty.
		if row.ID == "msg_legacy_file" && row.SearchText != "only.pdf" {
			t.Fatalf("attachment message search_text should be filename %q, got %q", "only.pdf", row.SearchText)
		}
		if row.ID == "msg_legacy_text" && row.SearchText == "" {
			t.Fatalf("legacy text message should have been extracted")
		}
	}

	// A second pass must find nothing left to do (no perpetual rescan of empty-text rows).
	var pending int64
	if err := db.Model(&domain.Message{}).
		Where("search_index_version < ?", domain.MessageSearchIndexVersion).
		Count(&pending).Error; err != nil {
		t.Fatalf("count pending: %v", err)
	}
	if pending != 0 {
		t.Fatalf("expected 0 pending rows after backfill, got %d", pending)
	}
}
