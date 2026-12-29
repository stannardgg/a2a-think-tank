package repository

import (
	"fmt"
	"log"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenSQLite opens the SQLite database with WAL mode and runs schema migrations.
func OpenSQLite(dbPath string, debug bool) (*gorm.DB, error) {
	logLevel := logger.Warn
	if debug {
		logLevel = logger.Info
	}

	dsn := fmt.Sprintf("file:%s?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on", dbPath)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying sql.DB: %w", err)
	}
	// SQLite works best with a single writer connection in WAL mode.
	sqlDB.SetMaxOpenConns(1)

	if err := autoMigrate(db); err != nil {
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
		&domain.Memory{},
		&domain.AppSetting{},
		&domain.ToolExecution{},
		&domain.QARunRecord{},
	); err != nil {
		return fmt.Errorf("auto migrate tables: %w", err)
	}

	// Best-effort FTS5 virtual table for long-term memory keyword search.
	// Requires building with `-tags fts5` on mattn/go-sqlite3.
	if err := db.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
			memory_id UNINDEXED,
			content
		);
	`).Error; err != nil {
		log.Printf("note: FTS5 virtual table skipped (%v); build with '-tags fts5' to enable", err)
	}

	return nil
}
