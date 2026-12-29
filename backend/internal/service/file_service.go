package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/google/uuid"
)

const MaxAttachmentSizeBytes = 20 * 1024 * 1024 // 20 MB

// AllowedMimePrefixes restricts uploads to safe multimodal types.
var AllowedMimePrefixes = []string{
	"image/",
	"text/",
	"application/pdf",
	"application/json",
	"application/markdown",
	"audio/",
}

// FileService handles attachment persistence, retrieval, and A2A input mode validation.
type FileService struct {
	repo    *repository.AttachmentRepo
	storage domain.FileStorage
}

func NewFileService(repo *repository.AttachmentRepo, storage domain.FileStorage) *FileService {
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
		return nil, fmt.Errorf("不支持的文件类型: %s", mimeType)
	}

	id := "att_" + uuid.NewString()[:8]
	dateDir := time.Now().Format("2006-01-02")
	storageKey := filepath.Join(dateDir, id+"_"+cleanName)

	limited := io.LimitReader(r, MaxAttachmentSizeBytes+1)
	written, hash, err := s.storage.Save(ctx, storageKey, limited)
	if err != nil {
		return nil, fmt.Errorf("save attachment: %w", err)
	}
	if written > MaxAttachmentSizeBytes {
		_ = s.storage.Delete(ctx, storageKey)
		return nil, fmt.Errorf("文件超过 20MB 上限")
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
		_ = s.storage.Delete(ctx, storageKey)
		return nil, err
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

// ValidateAgentInputModes checks whether agent's AgentCard supports all uploaded attachment MIME types.
func (s *FileService) ValidateAgentInputModes(agent *domain.Agent, attachments []domain.Attachment) error {
	if len(attachments) == 0 {
		return nil
	}
	modes := extractInputModes(agent.AgentCardJSON)
	for _, att := range attachments {
		if !mimeSupported(att.MimeType, modes) {
			return fmt.Errorf("Agent「%s」不支持 %s 类型的附件（当前仅支持: %s）", agent.Name, att.MimeType, strings.Join(modes, ", "))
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
			return nil, fmt.Errorf("open attachment %s: %w", att.ID, err)
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read attachment %s: %w", att.ID, readErr)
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
	lower := strings.ToLower(m)
	for _, p := range AllowedMimePrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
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
