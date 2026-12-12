// Package handlers provides HTTP request handlers for the ingestion service.
package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/uigs/ingestion/internal/models"
	"github.com/uigs/ingestion/internal/repository"
	shared "github.com/uigs/pkg/models"
	"github.com/uigs/pkg/redisx"
)

// EventStore is the storage the ingest handler needs.
type EventStore interface {
	CreateEventWithOutbox(ctx context.Context, event *models.IngestionEvent, message []byte) error
	GetEventByID(ctx context.Context, userID, eventID string) (*models.IngestionEvent, error)
	GetEventsByUser(ctx context.Context, userID string, limit int) ([]models.IngestionEvent, error)
}

// Kicker wakes the outbox relay.
type Kicker interface{ Kick() }

// Limiter decides whether a caller is within its request budget.
type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
}

// Idempotency stores the result of requests sent with an Idempotency-Key header.
type Idempotency interface {
	Begin(ctx context.Context, key string) (string, error)
	Complete(ctx context.Context, key, result string) error
	Abort(ctx context.Context, key string) error
}

// IngestLimits are per-user request budgets.
type IngestLimits struct {
	PerMinute int
}

// IngestHandler handles credential ingestion requests.
type IngestHandler struct {
	store   EventStore
	relay   Kicker
	limiter Limiter     // nil disables rate limiting (no Redis configured)
	idem    Idempotency // nil disables idempotency keys
	limits  IngestLimits
	logger  *slog.Logger
	now     func() time.Time
}

// NewIngestHandler wires the handler. limiter and idem may be nil.
func NewIngestHandler(store EventStore, relay Kicker, limiter Limiter, idem Idempotency, limits IngestLimits, logger *slog.Logger) *IngestHandler {
	if limits.PerMinute <= 0 {
		limits.PerMinute = 30
	}
	return &IngestHandler{store: store, relay: relay, limiter: limiter, idem: idem, limits: limits, logger: logger, now: time.Now}
}

func errorJSON(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": code, "message": msg})
}

// HandleIngest stores a credential and queues it for the graph engine.
// POST /api/v1/ingest
func (h *IngestHandler) HandleIngest(c *gin.Context) {
	ctx := c.Request.Context()
	userID := c.GetString("user_id")

	if !h.allow(c, "ingest:"+userID, h.limits.PerMinute) {
		return
	}

	var req models.IngestionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, "invalid_request", "Invalid request body: "+err.Error())
		return
	}
	if req.SourceType == shared.SourceTypeOIDC {
		// OIDC events are created only by the real sign-in callback; accepting them here
		// would let anyone post a fake "issued by accounts.google.com" identity.
		errorJSON(c, http.StatusUnprocessableEntity, "unsupported_source", "OIDC identities are added by signing in with the provider")
		return
	}
	if req.SourceType != shared.SourceTypeVC {
		// The graph engine would dead-letter anything else after we had answered "accepted".
		errorJSON(c, http.StatusUnprocessableEntity, "unsupported_source", "Only Verifiable Credentials (source_type VC) can be uploaded")
		return
	}
	if err := validateVC(req.Payload); err != nil {
		errorJSON(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error())
		return
	}

	idemKey := c.GetHeader("Idempotency-Key")
	if idemKey != "" && h.idem != nil {
		scoped := userID + ":" + idemKey
		existing, err := h.idem.Begin(ctx, scoped)
		switch {
		case errors.Is(err, redisx.ErrInProgress):
			errorJSON(c, http.StatusConflict, "in_progress", "A request with this Idempotency-Key is still being processed")
			return
		case err != nil:
			// Redis trouble must not block ingestion: carry on without the guarantee.
			h.logger.Warn("idempotency unavailable", "error", err)
			idemKey = ""
		case existing != "":
			c.JSON(http.StatusOK, models.IngestionResponse{EventID: existing, Status: "duplicate", Message: "Already ingested"})
			return
		}
	}

	resp, err := h.Ingest(ctx, userID, req.SourceType, req.Payload)
	if err != nil {
		h.logger.Error("ingest failed", "error", err, "user_id", userID)
		if idemKey != "" && h.idem != nil {
			if abortErr := h.idem.Abort(ctx, userID+":"+idemKey); abortErr != nil {
				h.logger.Warn("releasing idempotency key", "error", abortErr)
			}
		}
		errorJSON(c, http.StatusInternalServerError, "storage_error", "Failed to store event")
		return
	}
	if idemKey != "" && h.idem != nil {
		if err := h.idem.Complete(ctx, userID+":"+idemKey, resp.EventID); err != nil {
			h.logger.Warn("storing idempotency result", "error", err)
		}
	}
	c.JSON(http.StatusCreated, resp)
}

// Ingest stores an event for userID; used by the HTTP handler and the OIDC callback.
func (h *IngestHandler) Ingest(ctx context.Context, userID string, source shared.SourceType, payload map[string]any) (models.IngestionResponse, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return models.IngestionResponse{}, err
	}
	now := h.now().UTC()
	event := &models.IngestionEvent{
		EventID:    uuid.NewString(),
		UserID:     userID,
		SourceType: source,
		RawPayload: raw,
		Checksum:   checksum(raw),
		CreatedAt:  now,
	}
	message, err := json.Marshal(shared.QueueMessage{
		EventID: event.EventID, UserID: userID, SourceType: source, Payload: payload, Timestamp: now,
	})
	if err != nil {
		return models.IngestionResponse{}, err
	}
	if err := h.store.CreateEventWithOutbox(ctx, event, message); err != nil {
		return models.IngestionResponse{}, err
	}
	h.relay.Kick()
	h.logger.Info("event ingested", "event_id", event.EventID, "user_id", userID, "source_type", source)
	return models.IngestionResponse{EventID: event.EventID, Status: "accepted", Message: "Credential ingested successfully", CreatedAt: now}, nil
}

// HandleGetEvent returns one of the caller's events.
// GET /api/v1/events/:id
func (h *IngestHandler) HandleGetEvent(c *gin.Context) {
	if _, err := uuid.Parse(c.Param("id")); err != nil {
		errorJSON(c, http.StatusNotFound, "not_found", "Event not found")
		return
	}
	event, err := h.store.GetEventByID(c.Request.Context(), c.GetString("user_id"), c.Param("id"))
	if errors.Is(err, repository.ErrNotFound) {
		errorJSON(c, http.StatusNotFound, "not_found", "Event not found")
		return
	}
	if err != nil {
		h.logger.Error("get event failed", "error", err)
		errorJSON(c, http.StatusInternalServerError, "internal_error", "Failed to load event")
		return
	}
	c.JSON(http.StatusOK, event)
}

// HandleGetUserEvents lists the caller's recent events.
// GET /api/v1/events
func (h *IngestHandler) HandleGetUserEvents(c *gin.Context) {
	events, err := h.store.GetEventsByUser(c.Request.Context(), c.GetString("user_id"), 100)
	if err != nil {
		h.logger.Error("list events failed", "error", err)
		errorJSON(c, http.StatusInternalServerError, "internal_error", "Failed to retrieve events")
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": events, "count": len(events)})
}

// allow applies a rate limit, failing open if Redis is unavailable.
func (h *IngestHandler) allow(c *gin.Context, key string, limit int) bool {
	return allow(c, h.limiter, h.logger, key, limit)
}

func allow(c *gin.Context, limiter Limiter, logger *slog.Logger, key string, limit int) bool {
	if limiter == nil {
		return true
	}
	ok, err := limiter.Allow(c.Request.Context(), key, limit, time.Minute)
	if err != nil {
		logger.Warn("rate limiter unavailable, allowing request", "error", err)
		return true
	}
	if !ok {
		c.Header("Retry-After", "60")
		errorJSON(c, http.StatusTooManyRequests, "rate_limited", "Too many requests, try again in a minute")
		return false
	}
	return true
}

func validateVC(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var vc shared.VerifiableCredential
	if err := json.Unmarshal(raw, &vc); err != nil {
		// The decoder's text names Go types; the field is the part a caller can fix.
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return fmt.Errorf("%s has the wrong format for a Verifiable Credential", typeErr.Field)
		}
		return errors.New("payload is not a Verifiable Credential")
	}
	if err := vc.Validate(); err != nil {
		return err
	}
	if isReservedIssuer(vc.GetIssuerID()) || isReservedIssuer(vc.GetIssuerName()) { // the name is what people see
		return errors.New("issuer is reserved for sign-in providers; sign in with that provider instead")
	}
	for _, t := range vc.Type {
		if t == "OIDCCredential" {
			return errors.New("OIDCCredential is created by sign-in, not uploaded")
		}
	}
	return nil
}

// reservedIssuers are identity providers whose credentials only the sign-in
// callback may create, so an upload can't pose as a verified login.
var reservedIssuers = map[string]bool{
	"https://accounts.google.com": true,
	"accounts.google.com":         true,
	"google":                      true,
}

func isReservedIssuer(s string) bool {
	return reservedIssuers[strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), "/")]
}

func checksum(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// BodyLimit caps request bodies so one upload can't exhaust a 512 MB instance.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
