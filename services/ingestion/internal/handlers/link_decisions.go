package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/ingestion/internal/repository"
	shared "github.com/uigs/pkg/models"
)

// LinkDecisionStore records a user's answer to a suggested link.
type LinkDecisionStore interface {
	CreateLinkDecision(ctx context.Context, event *models.IngestionEvent, d shared.LinkDecision, message []byte) error
}

// LinkDecisionHandler records link confirmations and rejections for the graph engine.
type LinkDecisionHandler struct {
	store  LinkDecisionStore
	relay  Kicker
	logger *slog.Logger
	now    func() time.Time
}

// NewLinkDecisionHandler wires the handler; mount it behind auth.RequireService only.
func NewLinkDecisionHandler(store LinkDecisionStore, relay Kicker, logger *slog.Logger) *LinkDecisionHandler {
	return &LinkDecisionHandler{store: store, relay: relay, logger: logger, now: time.Now}
}

// linkDecisionRequest keeps `confirmed` a pointer: a body without it is a malformed
// request, not a rejection. Decoding straight into a bool would silently record
// "these are different people" for a caller that forgot the field.
type linkDecisionRequest struct {
	UserID    string `json:"user_id"`
	SourceID  string `json:"source_id"`
	TargetID  string `json:"target_id"`
	Confirmed *bool  `json:"confirmed"`
}

// decision is the answer, once valid() has confirmed it is present.
func (r linkDecisionRequest) decision() shared.LinkDecision {
	return shared.LinkDecision{SourceID: r.SourceID, TargetID: r.TargetID, Confirmed: *r.Confirmed}
}

// canonical orders the pair the same way the primary key does, so the same answer
// sent the other way round is recognised as a duplicate rather than a second row.
func (r *linkDecisionRequest) canonical() {
	if r.TargetID < r.SourceID {
		r.SourceID, r.TargetID = r.TargetID, r.SourceID
	}
}

func (r linkDecisionRequest) valid() bool {
	if _, err := uuid.Parse(r.UserID); err != nil || r.Confirmed == nil {
		return false
	}
	for _, id := range []string{r.SourceID, r.TargetID} {
		if id == "" || len(id) > maxGraphIDLen {
			return false
		}
	}
	return r.SourceID != r.TargetID
}

// Record stores the first answer for a pair; later ones get 409.
// POST /internal/v1/link-decisions
func (h *LinkDecisionHandler) Record(c *gin.Context) {
	var req linkDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil || !req.valid() {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "user_id, confirmed and two different credential ids are required")
		return
	}
	req.canonical()

	decision := req.decision()
	raw, err := json.Marshal(decision)
	if err != nil {
		h.fail(c, "encoding link decision", err)
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		h.fail(c, "encoding link decision", err)
		return
	}
	now := h.now().UTC()
	event := &models.IngestionEvent{
		EventID: uuid.NewString(), UserID: req.UserID, SourceType: shared.SourceTypeLink,
		RawPayload: raw, Checksum: checksum(raw), CreatedAt: now,
	}
	message, err := json.Marshal(shared.QueueMessage{
		EventID: event.EventID, UserID: req.UserID, SourceType: shared.SourceTypeLink, Payload: payload, Timestamp: now,
	})
	if err != nil {
		h.fail(c, "encoding queue message", err)
		return
	}

	err = h.store.CreateLinkDecision(c.Request.Context(), event, decision, message)
	switch {
	case errors.Is(err, repository.ErrAlreadyDecided):
		errorJSON(c, http.StatusConflict, "already_decided", "This link was already confirmed or rejected")
		return
	case errors.Is(err, repository.ErrUnknownUser):
		errorJSON(c, http.StatusUnprocessableEntity, "unknown_user", "No such user")
		return
	case err != nil:
		h.fail(c, "storing link decision", err)
		return
	}
	h.relay.Kick()
	h.logger.Info("link decision recorded", "event_id", event.EventID, "user_id", req.UserID,
		"source_id", decision.SourceID, "target_id", decision.TargetID, "confirmed", decision.Confirmed)
	c.JSON(http.StatusCreated, gin.H{"event_id": event.EventID})
}

func (h *LinkDecisionHandler) fail(c *gin.Context, what string, err error) {
	h.logger.Error(what, "error", err)
	errorJSON(c, http.StatusInternalServerError, "storage_error", "Failed to record link decision")
}
