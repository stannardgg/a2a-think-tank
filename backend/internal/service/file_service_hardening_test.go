package service_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

func newTestFileService(t *testing.T) *service.FileService {
	t.Helper()
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "files.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	repo := repository.NewAttachmentRepo(db)
	store := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	return service.NewFileService(repo, store)
}

func TestUploadRejectsDisguisedActiveContent(t *testing.T) {
	svc := newTestFileService(t)
	ctx := context.Background()

	// HTML masquerading as text/plain must be rejected by magic-byte/content sniffing.
	html := `<html><body><script>alert(1)</script></body></html>`
	if _, err := svc.Upload(ctx, "note.txt", "text/plain", strings.NewReader(html)); err == nil {
		t.Fatalf("expected HTML content disguised as text/plain to be rejected")
	}

	// HTML masquerading as PNG must be rejected.
	if _, err := svc.Upload(ctx, "evil.png", "image/png", strings.NewReader(html)); err == nil {
		t.Fatalf("expected HTML content disguised as image/png to be rejected")
	}

	// SVG (active content) is not in the allowlist.
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	if _, err := svc.Upload(ctx, "x.svg", "image/svg+xml", strings.NewReader(svg)); err == nil {
		t.Fatalf("expected image/svg+xml upload to be rejected")
	}

	// Declared text/html is rejected outright.
	if _, err := svc.Upload(ctx, "x.html", "text/html", strings.NewReader(html)); err == nil {
		t.Fatalf("expected text/html upload to be rejected")
	}

	// Legitimate plain text and PNG signature still succeed.
	if _, err := svc.Upload(ctx, "ok.txt", "text/plain", strings.NewReader("hello world")); err != nil {
		t.Fatalf("expected plain text upload to succeed, got %v", err)
	}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02}
	if _, err := svc.Upload(ctx, "ok.png", "image/png", strings.NewReader(string(png))); err != nil {
		t.Fatalf("expected PNG upload to succeed, got %v", err)
	}
}
