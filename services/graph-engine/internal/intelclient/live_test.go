package intelclient

import (
	"context"
	"os"
	"testing"

	"github.com/uigs/pkg/models"
)

// TestLive scores pairs against a running intelligence service. It is skipped unless
// INTELLIGENCE_URL is set, because the Python service is a separate container:
//
//	docker compose up -d intelligence
//	INTELLIGENCE_URL=http://localhost:8083 go test ./internal/intelclient -run TestLive
//
// It is the only check that the two languages agree on the wire format and the
// signature, which is exactly where a mistake would be invisible to unit tests.
func TestLive(t *testing.T) {
	base := os.Getenv("INTELLIGENCE_URL")
	if base == "" {
		t.Skip("set INTELLIGENCE_URL to run against a live intelligence service")
	}
	secret := os.Getenv("INTERNAL_HMAC_SECRET")
	if secret == "" {
		secret = "dev_only_internal_secret_change_me_0123456789"
	}
	client, err := NewClient(base, secret)
	if err != nil {
		t.Fatal(err)
	}
	pairs := []models.LinkPair{
		{
			PairID: "same-person",
			Left:   models.LinkSide{Attributes: map[string]string{"email": "deepak@example.com", "name": "B P Deepak"}, Issuer: "did:web:university.example", IssuanceDate: "2024-07-01"},
			Right:  models.LinkSide{Attributes: map[string]string{"email": "Deepak@Example.com", "name": "B P Deepak"}, Issuer: "did:web:employer.example", IssuanceDate: "2025-01-05"},
		},
		{
			PairID: "different-people",
			Left:   models.LinkSide{Attributes: map[string]string{"email": "deepak@example.com"}},
			Right:  models.LinkSide{Attributes: map[string]string{"email": "someone.else@example.com"}},
		},
	}
	result, err := client.Score(context.Background(), pairs, 0.6)
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if len(result.Scores) != 2 {
		t.Fatalf("scores = %+v", result.Scores)
	}
	same, different := result.Scores[0], result.Scores[1]
	if !same.AboveThreshold || same.Score < 0.6 {
		t.Errorf("the same person scored %v (above threshold: %v)", same.Score, same.AboveThreshold)
	}
	if different.AboveThreshold {
		t.Errorf("two different people scored %v", different.Score)
	}
	if len(same.Contributions) == 0 {
		t.Error("no explanation came back")
	}
	t.Logf("model=%s threshold=%.2f same=%.3f different=%.3f", result.Model, result.Threshold, same.Score, different.Score)
}
