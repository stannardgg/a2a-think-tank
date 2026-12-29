package service

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
)

const MaxAttachmentSizeBytes = 20 * 1024 * 1024 // 20 MB

// AllowedMimeTypes is the explicit allowlist of safe multimodal types.
// Active content types (text/html, image/svg+xml, javascript) are intentionally excluded.
var AllowedMimeTypes = map[string]bool{
	"image/png":            true,
	"image/jpeg":           true,
	"image/gif":            true,
	"image/webp":           true,
	"text/plain":           true,
	"text/markdown":        true,
	"text/csv":             true,
	"application/pdf":      true,
	"application/json":     true,
	"application/markdown": true,
}

// FileService handles attachment persistence, retrieval, and A2A input mode validation.
type FileService struct {
	repo    domain.AttachmentRepository
	storage domain.FileStorage
}

func NewFileService(repo domain.AttachmentRepository, storage domain.FileStorage) *FileService {
	return &FileService{
		repo:    repo,
		storage: storage,
	}
}

func (s *FileService) Upload(ctx context.Context, fileName, mimeType string, r io.Reader) (*domain.Attachment, error) {
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." {
		cleanName = "attachment"
	}
	if mimeType == "" || mimeType == "application/octet-stream" {
		if extMime := mime.TypeByExtension(filepath.Ext(cleanName)); extMime != "" {
			mimeType = extMime
		} else {
			mimeType = "application/octet-stream"
		}
	}
	// Strip MIME parameters like "; charset=utf-8"
	if idx := strings.Index(mimeType, ";"); idx != -1 {
		mimeType = strings.TrimSpace(mimeType[:idx])
	}

	if !isAllowedMime(mimeType) {
		return nil, domain.NewValidationError("不支持的文件类型: %s", mimeType)
	}

	// Sniff magic bytes / leading content to verify the declared MIME type matches actual content.
	buffered := bufio.NewReader(r)
	head, _ := buffered.Peek(512)
	detected := http.DetectContentType(head)
	if err := validateMimeAgainstContent(mimeType, detected); err != nil {
		return nil, err
	}

	id := domain.NewID("att_")
	dateDir := time.Now().Format("2006-01-02")
	storageKey := filepath.Join(dateDir, id+"_"+cleanName)

	limited := io.LimitReader(buffered, MaxAttachmentSizeBytes+1)
	written, hash, err := s.storage.Save(ctx, storageKey, limited)
	if err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("save attachment: %w", err))
	}
	if written > MaxAttachmentSizeBytes {
		if delErr := s.storage.Delete(ctx, storageKey); delErr != nil {
			obs.Logger(ctx).Warn("cleanup oversized attachment failed", "storage_key", storageKey, "error", delErr)
		}
		return nil, domain.NewValidationError("文件超过 20MB 上限")
	}

	att := &domain.Attachment{
		ID:         id,
		FileName:   cleanName,
		MimeType:   mimeType,
		SizeBytes:  written,
		StorageKey: storageKey,
		SHA256:     hash,
		CreatedAt:  time.Now(),
	}
	if err := s.repo.Create(ctx, att); err != nil {
		if delErr := s.storage.Delete(ctx, storageKey); delErr != nil {
			obs.Logger(ctx).Warn("cleanup orphan attachment failed", "storage_key", storageKey, "error", delErr)
		}
		return nil, domain.NewInternalError(err)
	}
	return att, nil
}

func (s *FileService) GetByID(ctx context.Context, id string) (*domain.Attachment, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *FileService) OpenContent(ctx context.Context, id string) (*domain.Attachment, io.ReadCloser, error) {
	att, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	rc, err := s.storage.Open(ctx, att.StorageKey)
	if err != nil {
		return nil, nil, err
	}
	return att, rc, nil
}

func (s *FileService) BindToMessage(ctx context.Context, attachmentIDs []string, messageID string) error {
	return s.repo.BindToMessage(ctx, attachmentIDs, messageID)
}

// BindToMessageTx binds attachments to a message inside the caller's transaction.
func (s *FileService) BindToMessageTx(ctx context.Context, tx *gorm.DB, attachmentIDs []string, messageID string) error {
	if s == nil || s.repo == nil || len(attachmentIDs) == 0 {
		return nil
	}
	return s.repo.WithTx(tx).BindToMessage(ctx, attachmentIDs, messageID)
}

// ValidateAgentInputModes checks whether agent's AgentCard supports all uploaded attachment MIME types.
func (s *FileService) ValidateAgentInputModes(agent *domain.Agent, attachments []domain.Attachment) error {
	if len(attachments) == 0 {
		return nil
	}
	modes := extractInputModes(agent.AgentCardJSON)
	for _, att := range attachments {
		if !mimeSupported(att.MimeType, modes) {
			return domain.NewValidationError("Agent「%s」不支持 %s 类型的附件（当前仅支持: %s）", agent.Name, att.MimeType, strings.Join(modes, ", "))
		}
	}
	return nil
}

// LoadAttachments fetches attachment records by IDs.
func (s *FileService) LoadAttachments(ctx context.Context, ids []string) ([]domain.Attachment, error) {
	return s.repo.GetByIDs(ctx, ids)
}

// BuildStoredFileParts creates lightweight Parts for DB persistence (using attachment:// logical URIs).
func (s *FileService) BuildStoredFileParts(attachments []domain.Attachment) []domain.Part {
	parts := make([]domain.Part, 0, len(attachments))
	for _, att := range attachments {
		parts = append(parts, domain.Part{
			Kind: "file",
			File: &domain.FilePart{
				Name:     att.FileName,
				MimeType: att.MimeType,
				URI:      "attachment://" + att.ID,
			},
		})
	}
	return parts
}

// BuildTransportFileParts creates A2A wire Parts with inline base64 bytes for multimodal delivery.
func (s *FileService) BuildTransportFileParts(ctx context.Context, attachments []domain.Attachment) ([]domain.Part, error) {
	parts := make([]domain.Part, 0, len(attachments))
	for _, att := range attachments {
		rc, err := s.storage.Open(ctx, att.StorageKey)
		if err != nil {
			return nil, domain.NewInternalError(fmt.Errorf("open attachment %s: %w", att.ID, err))
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			return nil, domain.NewInternalError(fmt.Errorf("read attachment %s: %w", att.ID, readErr))
		}
		parts = append(parts, domain.Part{
			Kind: "file",
			File: &domain.FilePart{
				Name:     att.FileName,
				MimeType: att.MimeType,
				Bytes:    base64.StdEncoding.EncodeToString(raw),
			},
		})
	}
	return parts, nil
}

func isAllowedMime(m string) bool {
	lower := strings.ToLower(strings.TrimSpace(m))
	if lower == "text/html" || lower == "application/xhtml+xml" || lower == "image/svg+xml" ||
		strings.Contains(lower, "javascript") || lower == "text/xml" || lower == "application/xml" {
		return false
	}
	if strings.HasPrefix(lower, "audio/") {
		return true
	}
	return AllowedMimeTypes[lower]
}

func normalizeSniffedMime(s string) string {
	if idx := strings.IndexByte(s, ';'); idx >= 0 {
		s = s[:idx]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// validateMimeAgainstContent rejects uploads whose sniffed content type contradicts the declared MIME
// type, or whose content is active web content capable of same-origin script execution.
func validateMimeAgainstContent(declared, detected string) error {
	d := normalizeSniffedMime(detected)
	if d == "text/html" || d == "image/svg+xml" || d == "application/xhtml+xml" || strings.Contains(d, "javascript") {
		return domain.NewValidationError("文件内容检测为不安全类型 %s，已拒绝上传", d)
	}
	decl := strings.ToLower(strings.TrimSpace(declared))
	mismatch := domain.NewValidationError("文件内容类型 (%s) 与声明类型 (%s) 不一致，已拒绝上传", d, decl)
	switch {
	case decl == "application/pdf":
		if d != "application/pdf" {
			return mismatch
		}
	case decl == "application/json" || decl == "application/markdown":
		if d != "text/plain" && d != "application/json" {
			return mismatch
		}
	case strings.HasPrefix(decl, "text/"):
		if !strings.HasPrefix(d, "text/") {
			return mismatch
		}
	case strings.HasPrefix(decl, "image/"):
		if !strings.HasPrefix(d, "image/") {
			return mismatch
		}
	case strings.HasPrefix(decl, "audio/"):
		if !strings.HasPrefix(d, "audio/") && d != "application/ogg" {
			return mismatch
		}
	}
	return nil
}

func extractInputModes(cardJSON string) []string {
	if cardJSON != "" {
		var card a2a.AgentCard
		if err := json.Unmarshal([]byte(cardJSON), &card); err == nil && len(card.DefaultInputModes) > 0 {
			return card.DefaultInputModes
		}
	}
	return []string{"text/plain"}
}

func mimeSupported(mimeType string, modes []string) bool {
	lower := strings.ToLower(mimeType)
	for _, m := range modes {
		lm := strings.ToLower(strings.TrimSpace(m))
		if lm == "*/*" || lm == lower {
			return true
		}
		if strings.HasSuffix(lm, "/*") {
			prefix := strings.TrimSuffix(lm, "*")
			if strings.HasPrefix(lower, prefix) {
				return true
			}
		}
	}
	return false
}
