// Package decisions records a user's answers (conflict resolutions and link
// confirmations) in ingestion's audit log, so a graph rebuilt from that log keeps them.
package decisions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/models"
)

// ErrAlreadyDecided means another answer for the same conflict or pair was recorded first.
var ErrAlreadyDecided = errors.New("already decided")

var errUnexpectedStatus = errors.New("unexpected response from ingestion")

// Client calls ingestion's internal decision endpoints with signed requests.
type Client struct {
	base string
	key  *auth.ServiceKey
	http *http.Client
	now  func() time.Time
}

// NewClient needs ingestion's base URL and the shared internal secret.
func NewClient(baseURL, secret string) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("ingestion URL is required")
	}
	key, err := auth.NewServiceKey(secret)
	if err != nil {
		return nil, err
	}
	return &Client{
		base: strings.TrimRight(baseURL, "/"),
		key:  key,
		// Long enough for a free-tier ingestion instance that is still waking up.
		http: &http.Client{Timeout: 30 * time.Second},
		now:  time.Now,
	}, nil
}

type decisionRequest struct {
	UserID string `json:"user_id"`
	models.Decision
}

type linkDecisionRequest struct {
	UserID string `json:"user_id"`
	models.LinkDecision
}

// Record stores a conflict resolution; ErrAlreadyDecided if the conflict already has one.
func (c *Client) Record(ctx context.Context, userID string, d models.Decision) error {
	return c.post(ctx, "/internal/v1/decisions", decisionRequest{UserID: userID, Decision: d})
}

// RecordLink stores a link answer; ErrAlreadyDecided if the pair already has one.
func (c *Client) RecordLink(ctx context.Context, userID string, d models.LinkDecision) error {
	return c.post(ctx, "/internal/v1/link-decisions", linkDecisionRequest{UserID: userID, LinkDecision: d})
}

func (c *Client) post(ctx context.Context, path string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encoding %s request: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building %s request: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.key.Sign(req, body, c.now())

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("calling %s: %w", path, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		// Drain the body so the connection can be reused for the next call.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		return nil
	case http.StatusConflict:
		return ErrAlreadyDecided
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %d %s", errUnexpectedStatus, resp.StatusCode, msg)
	}
}
