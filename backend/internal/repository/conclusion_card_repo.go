package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// ConclusionCardRepo persists structured group-chat conclusion cards in SQLite.
type ConclusionCardRepo struct {
	db *gorm.DB
}

func NewConclusionCardRepo(db *gorm.DB) *ConclusionCardRepo {
	return &ConclusionCardRepo{db: db}
}

func (r *ConclusionCardRepo) Create(ctx context.Context, card *domain.ConclusionCard) error {
	if card == nil {
		return domain.NewValidationError("conclusion card is required")
	}
	if strings.TrimSpace(card.ID) == "" {
		card.ID = domain.NewID("cc_")
	}
	if strings.TrimSpace(card.WorkspaceID) == "" {
		card.WorkspaceID = "ws_personal"
	}
	if strings.TrimSpace(card.CreatedBy) == "" {
		card.CreatedBy = "usr_local_owner"
	}
	if card.CreatedAt.IsZero() {
		card.CreatedAt = time.Now()
	}
	card.UpdatedAt = time.Now()
	dehydrateConclusionCard(card)
	return r.db.WithContext(ctx).Create(card).Error
}

func (r *ConclusionCardRepo) Update(ctx context.Context, card *domain.ConclusionCard) error {
	if card == nil {
		return domain.NewValidationError("conclusion card is required")
	}
	card.UpdatedAt = time.Now()
	dehydrateConclusionCard(card)
	res := r.db.WithContext(ctx).Save(card)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *ConclusionCardRepo) GetByID(ctx context.Context, id string) (*domain.ConclusionCard, error) {
	var card domain.ConclusionCard
	err := r.db.WithContext(ctx).First(&card, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hydrateConclusionCard(&card)
	return &card, nil
}

func (r *ConclusionCardRepo) ListByConversation(ctx context.Context, conversationID string, limit int) ([]domain.ConclusionCard, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var cards []domain.ConclusionCard
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ?", strings.TrimSpace(conversationID)).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&cards).Error; err != nil {
		return nil, err
	}
	for i := range cards {
		hydrateConclusionCard(&cards[i])
	}
	return cards, nil
}

func (r *ConclusionCardRepo) Delete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.ConclusionCard{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func dehydrateConclusionCard(card *domain.ConclusionCard) {
	if card == nil {
		return
	}
	marshal := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			return "[]"
		}
		return string(b)
	}
	card.ConclusionsJSON = marshal(card.Conclusions)
	card.DivergencesJSON = marshal(card.Divergences)
	card.EvidencesJSON = marshal(card.Evidences)
	card.HypothesesJSON = marshal(card.Hypotheses)
	card.ActionItemsJSON = marshal(card.ActionItems)
	card.CitationsJSON = marshal(card.Citations)
	b, err := json.Marshal(card.Metrics)
	if err != nil {
		card.MetricsJSON = "{}"
	} else {
		card.MetricsJSON = string(b)
	}
}

func hydrateConclusionCard(card *domain.ConclusionCard) {
	if card == nil {
		return
	}
	unmarshal := func(raw string, dst any) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		_ = json.Unmarshal([]byte(raw), dst)
	}
	unmarshal(card.ConclusionsJSON, &card.Conclusions)
	unmarshal(card.DivergencesJSON, &card.Divergences)
	unmarshal(card.EvidencesJSON, &card.Evidences)
	unmarshal(card.HypothesesJSON, &card.Hypotheses)
	unmarshal(card.ActionItemsJSON, &card.ActionItems)
	unmarshal(card.CitationsJSON, &card.Citations)
	unmarshal(card.MetricsJSON, &card.Metrics)
	if card.Conclusions == nil {
		card.Conclusions = []domain.ConclusionItem{}
	}
	if card.Divergences == nil {
		card.Divergences = []domain.DivergenceItem{}
	}
	if card.Evidences == nil {
		card.Evidences = []domain.EvidenceEntry{}
	}
	if card.Hypotheses == nil {
		card.Hypotheses = []domain.HypothesisItem{}
	}
	if card.ActionItems == nil {
		card.ActionItems = []domain.ActionItem{}
	}
	if card.Citations == nil {
		card.Citations = []domain.CitationRef{}
	}
}
