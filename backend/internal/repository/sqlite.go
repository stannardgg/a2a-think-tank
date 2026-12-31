package repository

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SQLite tuning applied on every pooled connection via DSN parameters.
const (
	// readerPoolSize is the number of concurrent read-only connections in WAL mode.
	readerPoolSize = 4
	// searchBackfillBatchSize bounds memory and write-lock duration while reindexing legacy messages.
	searchBackfillBatchSize = 500
)

// sqliteDSN builds the go-sqlite3 DSN with performance pragmas applied per connection.
func sqliteDSN(dbPath string, readOnly bool) string {
	// Readers keep a small page cache (8MB) since they are pooled and mostly serve point
	// lookups/tail scans; the single writer keeps the larger cache for compaction workloads.
	cacheSizeKB := 8000
	params := []string{
		"_busy_timeout=10000",
		"_foreign_keys=on",
		"_synchronous=NORMAL",
		"_temp_store=MEMORY",
		fmt.Sprintf("_cache_size=-%d", cacheSizeKB),
		"_mmap_size=268435456",
	}
	if readOnly {
		params = append(params, "_query_only=1")
	} else {
		params = append(params, "_journal_mode=WAL", "_txlock=immediate")
	}
	return fmt.Sprintf("file:%s?%s", dbPath, strings.Join(params, "&"))
}

// rwConnPool routes read queries to a multi-connection read-only pool and all writes
// (including transactions) to a dedicated single-connection writer pool. SQLite in WAL
// mode allows readers to proceed concurrently with the single writer.
type rwConnPool struct {
	writer *sql.DB
	reader *sql.DB
}

func (p *rwConnPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return p.writer.PrepareContext(ctx, query)
}

func (p *rwConnPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return p.writer.ExecContext(ctx, query, args...)
}

func (p *rwConnPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return p.reader.QueryContext(ctx, query, args...)
}

func (p *rwConnPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return p.reader.QueryRowContext(ctx, query, args...)
}

// BeginTx implements gorm.TxBeginner so that transactions are pinned to the writer connection.
func (p *rwConnPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	return p.writer.BeginTx(ctx, opts)
}

// GetDBConn implements gorm.GetDBConnector (used by db.DB() and health checks).
func (p *rwConnPool) GetDBConn() (*sql.DB, error) {
	return p.writer, nil
}

// Close closes both pools.
func (p *rwConnPool) Close() error {
	var firstErr error
	if p.reader != nil {
		if err := p.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if p.writer != nil {
		if err := p.writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// CloseSQLite closes the writer and reader connection pools backing db.
func CloseSQLite(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	searchBackfillWG.Wait()
	if pool, ok := db.ConnPool.(*rwConnPool); ok && pool != nil {
		return pool.Close()
	}
	if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
		return sqlDB.Close()
	}
	return nil
}

// ftsAvailable records whether the FTS5 virtual tables could be created at startup.
var ftsAvailable atomic.Bool

// FTSAvailable reports whether SQLite FTS5 indexes are usable in this process.
func FTSAvailable() bool { return ftsAvailable.Load() }

// OpenSQLite opens the SQLite database with a dedicated writer connection and a concurrent
// read-only pool (WAL mode), tunes pragmas, and runs schema migrations.
func OpenSQLite(dbPath string, debug bool) (*gorm.DB, error) {
	logLevel := logger.Warn
	if debug {
		logLevel = logger.Info
	}

	writerDB, err := sql.Open("sqlite3", sqliteDSN(dbPath, false))
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	// A single writer connection serializes writes and avoids SQLITE_BUSY lock upgrades.
	writerDB.SetMaxOpenConns(1)
	writerDB.SetMaxIdleConns(1)

	readerDB, err := sql.Open("sqlite3", sqliteDSN(dbPath, true))
	if err != nil {
		_ = writerDB.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	readerDB.SetMaxOpenConns(readerPoolSize)
	readerDB.SetMaxIdleConns(readerPoolSize)

	// Ensure the database file exists and WAL mode is active before opening read-only connections.
	if err := writerDB.Ping(); err != nil {
		_ = readerDB.Close()
		_ = writerDB.Close()
		return nil, fmt.Errorf("ping sqlite writer: %w", err)
	}

	pool := &rwConnPool{writer: writerDB, reader: readerDB}
	db, err := gorm.Open(sqlite.New(sqlite.Config{
		DriverName: "sqlite3",
		DSN:        sqliteDSN(dbPath, false),
		Conn:       pool,
	}), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if err := autoMigrate(db); err != nil {
		_ = CloseSQLite(db)
		return nil, err
	}

	return db, nil
}

func autoMigrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&domain.Agent{},
		&domain.Conversation{},
		&domain.ConversationMember{},
		&domain.Message{},
		&domain.Attachment{},
		&domain.TaskRun{},
		&domain.TaskCheckpoint{},
		&domain.Memory{},
		&domain.AppSetting{},
		&domain.ToolExecution{},
		&domain.QARunRecord{},
		&domain.TokenUsageRecord{},
		&domain.TokenUsageRollup{},
		&domain.ScheduledAgentTask{},
		&domain.ScheduledAgentRun{},
		&domain.ConclusionCard{},
		&domain.RemoteAgentCatalogSource{},
		&domain.RemoteAgentCatalogEntry{},
	); err != nil {
		return fmt.Errorf("auto migrate tables: %w", err)
	}

	// Composite index for fast cursor-based history pagination and latest-window seeks.
	if err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_messages_conv_created_id
		ON messages (conversation_id, created_at, id);
	`).Error; err != nil {
		slog.Warn("composite message index skipped", "error", err)
	}
	for _, stmt := range additionalIndexStatements {
		if err := db.Exec(stmt).Error; err != nil {
			slog.Warn("supplementary index skipped", "sql", stmt, "error", err)
		}
	}

	// Best-effort FTS5 virtual table for long-term memory keyword search, using the trigram
	// tokenizer so CJK substrings work with MATCH instead of LIKE scans.
	if err := ensureMemoriesFTS(db); err != nil {
		slog.Warn("FTS5 virtual table skipped; build with FTS5 support to enable", "error", err)
	}

	// FTS5 virtual table for chat message keyword search, using the trigram tokenizer so that
	// CJK and arbitrary substring queries can use MATCH instead of full-table LIKE scans.
	if err := ensureMessagesFTS(db); err != nil {
		slog.Warn("messages_fts virtual table skipped", "error", err)
	}

	// Backfill search_text / FTS index for legacy rows after startup returns so large message
	// tables (thousands of rows) never delay the HTTP server from becoming ready.
	startBackgroundSearchBackfill(db)

	// Materialize token usage aggregates from legacy raw records when rollups are absent.
	if err := backfillTokenUsageRollups(db); err != nil {
		slog.Warn("token usage rollup backfill warning", "error", err)
	}

	return nil
}

// additionalIndexStatements are secondary indexes added after the core schema migration.
var additionalIndexStatements = []string{
	`CREATE INDEX IF NOT EXISTS idx_messages_search_index_version ON messages (search_index_version)`,
	`CREATE INDEX IF NOT EXISTS idx_messages_status ON messages (status)`,
	`CREATE INDEX IF NOT EXISTS idx_task_runs_status ON task_runs (status)`,
	`CREATE INDEX IF NOT EXISTS idx_task_checkpoints_conv_status ON task_checkpoints (conversation_id, status)`,
	`CREATE INDEX IF NOT EXISTS idx_scheduled_agent_runs_status ON scheduled_agent_runs (status)`,
	`CREATE INDEX IF NOT EXISTS idx_tool_executions_attachment_id ON tool_executions (attachment_id)`,
	`CREATE INDEX IF NOT EXISTS idx_conclusion_cards_conv_created ON conclusion_cards (conversation_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_conclusion_cards_ws_conv ON conclusion_cards (workspace_id, conversation_id, created_at)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_catalog_entries_ws_source_slug ON remote_agent_catalog_entries (workspace_id, source_id, slug)`,
	`CREATE INDEX IF NOT EXISTS idx_catalog_entries_ws_health ON remote_agent_catalog_entries (workspace_id, health_status)`,
	`CREATE INDEX IF NOT EXISTS idx_catalog_entries_ws_category ON remote_agent_catalog_entries (workspace_id, category)`,
	`CREATE INDEX IF NOT EXISTS idx_agents_catalog_entry ON agents (catalog_entry_id)`,
	`CREATE INDEX IF NOT EXISTS idx_attachments_created_at ON attachments (created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_tool_executions_conv_created ON tool_executions (conversation_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_token_usage_records_conv_created ON token_usage_records (conversation_id, created_at)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_conversation_members_conv_agent ON conversation_members (conversation_id, agent_id)`,
}

var searchBackfillWG sync.WaitGroup

// WaitForSearchBackfill blocks until any background FTS backfill started by OpenSQLite completes.
func WaitForSearchBackfill() { searchBackfillWG.Wait() }

func startBackgroundSearchBackfill(db *gorm.DB) {
	searchBackfillWG.Add(1)
	go func() {
		defer searchBackfillWG.Done()
		if err := backfillMessageSearchIndex(db); err != nil {
			slog.Warn("message search backfill warning", "error", err)
		}
	}()
}

// ensureMemoriesFTS (re)creates the trigram-tokenized memories_fts table when missing or when
// an older non-trigram schema is detected, then repopulates it from the memories table.
func ensureMemoriesFTS(db *gorm.DB) error {
	var existingSQL string
	row := db.Raw(`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'memories_fts'`).Row()
	needsRebuild := false
	if err := row.Scan(&existingSQL); err == nil && existingSQL != "" && !strings.Contains(strings.ToLower(existingSQL), "trigram") {
		if err := db.Exec("DROP TABLE memories_fts").Error; err != nil {
			return err
		}
		needsRebuild = true
	}
	if err := db.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
			memory_id UNINDEXED,
			content,
			tokenize='trigram'
		);
	`).Error; err != nil {
		return err
	}
	if needsRebuild {
		var rows []struct {
			ID      string
			Content string
		}
		if err := db.Model(&domain.Memory{}).Select("id, content").Find(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			if err := db.Exec("INSERT INTO memories_fts (memory_id, content) VALUES (?, ?)", r.ID, r.Content).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureMessagesFTS creates the trigram-tokenized messages FTS index. If an older
// non-trigram table exists, it is rebuilt and all messages are scheduled for reindexing.
func ensureMessagesFTS(db *gorm.DB) error {
	var existingSQL string
	row := db.Raw(`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'messages_fts'`).Row()
	if err := row.Scan(&existingSQL); err == nil && existingSQL != "" && !strings.Contains(strings.ToLower(existingSQL), "trigram") {
		if err := db.Exec("DROP TABLE messages_fts").Error; err != nil {
			return err
		}
		if err := db.Exec("UPDATE messages SET search_index_version = 0").Error; err != nil {
			return err
		}
		existingSQL = ""
	}

	if err := db.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
			message_id UNINDEXED,
			conversation_id UNINDEXED,
			content,
			tokenize='trigram'
		);
	`).Error; err != nil {
		ftsAvailable.Store(false)
		return err
	}
	ftsAvailable.Store(true)
	return nil
}

// backfillMessageSearchIndex reindexes legacy messages page by page inside transactions.
// It relies on search_index_version so messages with no extractable text (e.g. pure binary
// attachments) are stamped once and never re-scanned on subsequent startups.
func backfillMessageSearchIndex(db *gorm.DB) error {
	version := domain.MessageSearchIndexVersion
	for {
		var rows []struct {
			ID             string
			ConversationID string
			PartsJSON      string
			SearchText     string
		}
		if err := db.Model(&domain.Message{}).
			Select("id, conversation_id, parts_json, search_text").
			Where("search_index_version < ?", version).
			Order("id ASC").
			Limit(searchBackfillBatchSize).
			Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				text := strings.TrimSpace(row.SearchText)
				if text == "" && row.PartsJSON != "" && row.PartsJSON != "[]" {
					text = domain.ExtractPartsSearchText(row.PartsJSON)
				}
				if err := tx.Model(&domain.Message{}).
					Where("id = ?", row.ID).
					Updates(map[string]any{
						"search_text":          text,
						"search_index_version": version,
					}).Error; err != nil {
					return err
				}
				if !ftsAvailable.Load() {
					continue
				}
				if err := tx.Exec("DELETE FROM messages_fts WHERE message_id = ?", row.ID).Error; err != nil {
					return err
				}
				if text != "" {
					if err := tx.Exec(
						"INSERT INTO messages_fts (message_id, conversation_id, content) VALUES (?, ?, ?)",
						row.ID, row.ConversationID, text,
					).Error; err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(rows) < searchBackfillBatchSize {
			return nil
		}
	}
}
