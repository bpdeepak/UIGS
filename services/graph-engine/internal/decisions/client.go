// Package decisions records conflict resolutions in ingestion's audit log, so a
// graph rebuilt from that log keeps them.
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

// ErrAlreadyDecided means another decision for the conflict was recorded first.
var ErrAlreadyDecided = errors.New("conflict already decided")

var errUnexpectedStatus = errors.New("unexpected response from ingestion")

// Client calls ingestion's internal decisions endpoint with signed requests.
type Client struct {
	url  string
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
		url: strings.TrimRight(baseURL, "/") + "/internal/v1/decisions",
		key: key,
		// Long enough for a free-tier ingestion instance that is still waking up.
		http: &http.Client{Timeout: 30 * time.Second},
		now:  time.Now,
	}, nil
}

type request struct {
	UserID string `json:"user_id"`
	models.Decision
}

// Record stores the decision; ErrAlreadyDecided if the conflict already has one.
func (c *Client) Record(ctx context.Context, userID string, d models.Decision) error {
	body, err := json.Marshal(request{UserID: userID, Decision: d})
	if err != nil {
		return fmt.Errorf("encoding decision: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building decision request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.key.Sign(req, body, c.now())

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("recording decision: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		return nil
	case http.StatusConflict:
		return ErrAlreadyDecided
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %d %s", errUnexpectedStatus, resp.StatusCode, msg)
	}
}
