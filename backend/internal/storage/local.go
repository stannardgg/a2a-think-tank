package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LocalDiskStorage implements domain.FileStorage on the local filesystem.
type LocalDiskStorage struct {
	baseDir string
}

// NewLocalDiskStorage creates a local storage backend rooted at baseDir.
func NewLocalDiskStorage(baseDir string) *LocalDiskStorage {
	return &LocalDiskStorage{baseDir: baseDir}
}

// Save writes r to baseDir/key, returning bytes written and SHA-256 hex digest.
func (s *LocalDiskStorage) Save(_ context.Context, key string, r io.Reader) (int64, string, error) {
	fullPath, err := s.safePath(key)
	if err != nil {
		return 0, "", err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return 0, "", fmt.Errorf("create attachment dir: %w", err)
	}

	f, err := os.Create(fullPath)
	if err != nil {
		return 0, "", fmt.Errorf("create attachment file: %w", err)
	}
	defer f.Close()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(f, hasher), r)
	if err != nil {
		return 0, "", fmt.Errorf("write attachment: %w", err)
	}
	return written, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Open returns a reader for the stored attachment.
func (s *LocalDiskStorage) Open(_ context.Context, key string) (io.ReadCloser, error) {
	fullPath, err := s.safePath(key)
	if err != nil {
		return nil, err
	}
	return os.Open(fullPath)
}

// Delete removes the stored attachment if it exists.
func (s *LocalDiskStorage) Delete(_ context.Context, key string) error {
	fullPath, err := s.safePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *LocalDiskStorage) safePath(key string) (string, error) {
	cleaned := filepath.Clean(strings.TrimPrefix(key, "/"))
	fullPath := filepath.Join(s.baseDir, cleaned)
	rel, err := filepath.Rel(s.baseDir, fullPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("invalid storage key: %q", key)
	}
	return fullPath, nil
}
