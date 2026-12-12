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

// maxGraphIDLen bounds graph ids from the graph engine (UUIDs today).
const maxGraphIDLen = 64

// DecisionStore records conflict decisions.
type DecisionStore interface {
	CreateDecision(ctx context.Context, event *models.IngestionEvent, d shared.Decision, message []byte) error
}

// DecisionHandler records conflict resolutions for the graph engine.
type DecisionHandler struct {
	store  DecisionStore
	relay  Kicker
	logger *slog.Logger
	now    func() time.Time
}

// NewDecisionHandler wires the handler; mount it behind auth.RequireService only.
func NewDecisionHandler(store DecisionStore, relay Kicker, logger *slog.Logger) *DecisionHandler {
	return &DecisionHandler{store: store, relay: relay, logger: logger, now: time.Now}
}

type decisionRequest struct {
	UserID string `json:"user_id"`
	shared.Decision
}

func (r decisionRequest) valid() bool {
	if _, err := uuid.Parse(r.UserID); err != nil {
		return false
	}
	for _, id := range []string{r.ConflictID, r.ClaimAID, r.ClaimBID, r.PreferredClaimID} {
		if id == "" || len(id) > maxGraphIDLen {
			return false
		}
	}
	return r.PreferredClaimID == r.ClaimAID || r.PreferredClaimID == r.ClaimBID
}

// Record stores the first decision for a conflict; later ones get 409.
// POST /internal/v1/decisions
func (h *DecisionHandler) Record(c *gin.Context) {
	var req decisionRequest
	if err := c.ShouldBindJSON(&req); err != nil || !req.valid() {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "user_id, conflict_id and both claim ids are required; the preferred claim must be one of them")
		return
	}

	raw, err := json.Marshal(req.Decision)
	if err != nil {
		h.fail(c, "encoding decision", err)
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		h.fail(c, "encoding decision", err)
		return
	}
	now := h.now().UTC()
	event := &models.IngestionEvent{
		EventID: uuid.NewString(), UserID: req.UserID, SourceType: shared.SourceTypeDecision,
		RawPayload: raw, Checksum: checksum(raw), CreatedAt: now,
	}
	message, err := json.Marshal(shared.QueueMessage{
		EventID: event.EventID, UserID: req.UserID, SourceType: shared.SourceTypeDecision, Payload: payload, Timestamp: now,
	})
	if err != nil {
		h.fail(c, "encoding queue message", err)
		return
	}

	err = h.store.CreateDecision(c.Request.Context(), event, req.Decision, message)
	switch {
	case errors.Is(err, repository.ErrAlreadyDecided):
		errorJSON(c, http.StatusConflict, "already_decided", "This conflict was already resolved")
		return
	case errors.Is(err, repository.ErrUnknownUser):
		errorJSON(c, http.StatusUnprocessableEntity, "unknown_user", "No such user")
		return
	case err != nil:
		h.fail(c, "storing decision", err)
		return
	}
	h.relay.Kick()
	h.logger.Info("decision recorded", "event_id", event.EventID, "user_id", req.UserID, "conflict_id", req.ConflictID)
	c.JSON(http.StatusCreated, gin.H{"event_id": event.EventID})
}

func (h *DecisionHandler) fail(c *gin.Context, what string, err error) {
	h.logger.Error(what, "error", err)
	errorJSON(c, http.StatusInternalServerError, "storage_error", "Failed to record decision")
}
