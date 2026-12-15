package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/uigs/ingestion/internal/models"
	shared "github.com/uigs/pkg/models"
)

// maxResetCredentials bounds one reset; the demo seeds a handful.
const maxResetCredentials = 20

// maxReplayedLinks bounds the answers carried into one reset, so a reset event stays
// a small message. The demo user gives a handful of answers.
const maxReplayedLinks = 200

// LinkDecisions lists the answers already recorded for a user. *repository.PostgresRepository
// implements it.
type LinkDecisions interface {
	ListLinkDecisions(ctx context.Context, userID string) ([]shared.LinkDecision, error)
}

// DemoResetHandler replaces the demo account's graph with a fresh set of credentials.
type DemoResetHandler struct {
	store      EventStore
	links      LinkDecisions
	relay      Kicker
	demoUserID string
	logger     *slog.Logger
	now        func() time.Time
}

// NewDemoResetHandler wires the handler; mount it behind auth.RequireService only.
func NewDemoResetHandler(store EventStore, links LinkDecisions, relay Kicker, demoUserID string, logger *slog.Logger) *DemoResetHandler {
	return &DemoResetHandler{store: store, links: links, relay: relay, demoUserID: demoUserID, logger: logger, now: time.Now}
}

type resetRequest struct {
	Credentials []map[string]any `json:"credentials" binding:"required"`
}

// Reset records one RESET event carrying every credential, so the graph engine
// swaps the demo graph in a single step. Only the demo user can be reset.
// POST /internal/v1/demo/reset
func (h *DemoResetHandler) Reset(c *gin.Context) {
	var req resetRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Credentials) > maxResetCredentials {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "credentials must be a list of at most 20 JSON objects")
		return
	}
	for _, cred := range req.Credentials {
		if cred == nil {
			errorJSON(c, http.StatusBadRequest, "invalid_request", "every credential must be a JSON object")
			return
		}
	}

	reset := shared.Reset{Credentials: make([]shared.ResetCredential, len(req.Credentials))}
	for i, cred := range req.Credentials {
		reset.Credentials[i] = shared.ResetCredential{EventID: uuid.NewString(), Payload: cred}
	}
	// The answers the user already gave travel with the reset: a rebuilt graph starts
	// with no edges, and a decided pair without its edge is suggested again and can
	// never be answered a second time.
	if h.links != nil {
		decided, err := h.links.ListLinkDecisions(c.Request.Context(), h.demoUserID)
		if err != nil {
			h.fail(c, "listing link decisions for the reset", err)
			return
		}
		if len(decided) > maxReplayedLinks {
			decided = decided[:maxReplayedLinks]
		}
		reset.Links = decided
	}
	raw, err := json.Marshal(reset)
	if err != nil {
		h.fail(c, "encoding reset", err)
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		h.fail(c, "encoding reset", err)
		return
	}

	now := h.now().UTC()
	event := &models.IngestionEvent{
		EventID: uuid.NewString(), UserID: h.demoUserID, SourceType: shared.SourceTypeReset,
		RawPayload: raw, Checksum: checksum(raw), CreatedAt: now,
	}
	message, err := json.Marshal(shared.QueueMessage{
		EventID: event.EventID, UserID: h.demoUserID, SourceType: shared.SourceTypeReset, Payload: payload, Timestamp: now,
	})
	if err != nil {
		h.fail(c, "encoding queue message", err)
		return
	}
	if err := h.store.CreateEventWithOutbox(c.Request.Context(), event, message); err != nil {
		h.fail(c, "storing reset", err)
		return
	}
	h.relay.Kick()
	h.logger.Info("demo reset recorded", "event_id", event.EventID, "credentials", len(reset.Credentials),
		"links", len(reset.Links))
	c.JSON(http.StatusCreated, gin.H{"event_id": event.EventID, "credentials": len(reset.Credentials), "links": len(reset.Links)})
}

func (h *DemoResetHandler) fail(c *gin.Context, what string, err error) {
	h.logger.Error(what, "error", err)
	errorJSON(c, http.StatusInternalServerError, "storage_error", "Failed to record the reset")
}
