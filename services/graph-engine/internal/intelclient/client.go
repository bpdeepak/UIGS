// Package intelclient calls the intelligence service for link scores and assistant
// answers. Requests are HMAC-signed with the shared internal secret, the same scheme
// the Go services use for their own internal calls.
package intelclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/uigs/pkg/auth"
	"github.com/uigs/pkg/models"
)

// ErrAssistantBusy means the model is rate limited or its provider is down. On a
// free tier that is a normal state, so the caller shows a notice, not an error.
var ErrAssistantBusy = errors.New("assistant is busy")

// ErrAssistantDisabled means no model key is configured on the service.
var ErrAssistantDisabled = errors.New("assistant is disabled")

// ErrAssistantUnavailable means the service has a model configured but the provider
// refused the call: a wrong key, a retired or misspelled model name, a malformed
// request. Retrying does not fix it the way a rate limit does, so it must not reach
// the dashboard as "busy".
var ErrAssistantUnavailable = errors.New("assistant provider refused the request")

// ErrAssistantUnusable means the provider answered but nothing in the reply could be
// read as an answer. Asking again often works, so it is reported on its own rather
// than as a broken deployment.
var ErrAssistantUnusable = errors.New("assistant returned no usable answer")

// ErrRejected means the intelligence service refused the request itself: a wrong
// secret, a body it will not parse, a contract the two services no longer share. It
// does not fix itself the way a timeout does, so callers surface it instead of
// falling back to the last good answer.
var ErrRejected = errors.New("intelligence service rejected the request")

var errUnexpectedStatus = errors.New("unexpected response from intelligence")

// maxResponseBody bounds what a broken or hostile service can make us buffer. A
// scored batch is a few hundred pairs; a megabyte is far more than that and small
// enough that a runaway response cannot exhaust a 512 MB instance.
const maxResponseBody = 1 << 20

// ScoreResult is the scorer's answer for a batch of pairs.
type ScoreResult struct {
	Model     string             `json:"model"`
	Threshold float64            `json:"threshold"`
	Scores    []models.LinkScore `json:"scores"`
}

// identityTTL bounds how stale the reported model and prompt version may be. A
// redeploy shows up in the answer cache key within a minute.
const identityTTL = time.Minute

// Client talks to the intelligence service.
type Client struct {
	base string
	key  *auth.ServiceKey
	http *http.Client
	now  func() time.Time

	mu             sync.Mutex
	identityModel  string
	identityPrompt string
	identityAt     time.Time
}

// NewClient needs the service's base URL and the shared internal secret.
func NewClient(baseURL, secret string) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("intelligence URL is required")
	}
	key, err := auth.NewServiceKey(secret)
	if err != nil {
		return nil, err
	}
	return &Client{
		base: strings.TrimRight(baseURL, "/"),
		key:  key,
		// Long enough for a free-tier instance that is still waking up.
		http: &http.Client{Timeout: 30 * time.Second},
		now:  time.Now,
	}, nil
}

// Score asks for a score and an explanation for every pair.
func (c *Client) Score(ctx context.Context, pairs []models.LinkPair, threshold float64) (ScoreResult, error) {
	var result ScoreResult
	err := c.post(ctx, "/v1/links/score", map[string]any{"pairs": pairs, "threshold": threshold}, &result)
	return result, err
}

// AssistantIdentity names the model and prompt the service is answering with, so an
// answer cached under one of them is not served after either changes. The values come
// from the service's own /health and are held for a minute; an unreachable service
// reports empty strings, which simply keeps the current cache entries.
func (c *Client) AssistantIdentity(ctx context.Context) (model, promptVersion string) {
	c.mu.Lock()
	if !c.identityAt.IsZero() && c.now().Sub(c.identityAt) < identityTTL {
		model, promptVersion = c.identityModel, c.identityPrompt
		c.mu.Unlock()
		return model, promptVersion
	}
	c.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/health", nil)
	if err != nil {
		return "", ""
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ""
	}
	var body struct {
		Model  string `json:"assistant_model"`
		Prompt string `json:"assistant_prompt_version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&body); err != nil {
		return "", ""
	}
	c.mu.Lock()
	c.identityModel, c.identityPrompt, c.identityAt = body.Model, body.Prompt, c.now()
	c.mu.Unlock()
	return body.Model, body.Prompt
}

// Ask sends one question about a graph slice.
func (c *Client) Ask(ctx context.Context, req models.AskRequest) (models.AskResponse, error) {
	var answer models.AskResponse
	err := c.post(ctx, "/v1/assistant/ask", req, &answer)
	return answer, err
}

func (c *Client) post(ctx context.Context, path string, payload, out any) error {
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

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return ErrAssistantBusy
	case resp.StatusCode == http.StatusServiceUnavailable:
		// The service uses 503 for both "no key configured" and "the provider
		// refused", and the two need different fixes. The body says which.
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if bytes.Contains(msg, []byte("assistant_unparseable")) {
			return fmt.Errorf("%w: %s", ErrAssistantUnusable, msg)
		}
		if bytes.Contains(msg, []byte("assistant_provider_error")) {
			return fmt.Errorf("%w: %s", ErrAssistantUnavailable, msg)
		}
		return ErrAssistantDisabled
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %d %s", ErrRejected, resp.StatusCode, msg)
	case resp.StatusCode != http.StatusOK:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %d %s", errUnexpectedStatus, resp.StatusCode, msg)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return fmt.Errorf("reading %s response: %w", path, err)
	}
	if len(raw) > maxResponseBody {
		return fmt.Errorf("%w: response larger than %d bytes", errUnexpectedStatus, maxResponseBody)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decoding %s response: %w", path, err)
	}
	return nil
}
