package assistant

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/uigs/pkg/models"
)

type fakeStore struct {
	context models.AskContext
	err     error
}

func (f *fakeStore) AssistantContext(context.Context, string) (models.AskContext, error) {
	return f.context, f.err
}

type fakeClient struct {
	answer models.AskResponse
	err    error
	calls  int
	got    models.AskRequest
}

func (f *fakeClient) Ask(_ context.Context, req models.AskRequest) (models.AskResponse, error) {
	f.calls++
	f.got = req
	return f.answer, f.err
}

type fakeBudget struct {
	ok    bool
	err   error
	calls int
}

func (f *fakeBudget) Take(context.Context, string, int) (bool, error) {
	f.calls++
	return f.ok, f.err
}

type fakeCache struct {
	answer models.AskResponse
	ok     bool
	key    string
	saved  models.AskResponse
}

func (f *fakeCache) Load(_ context.Context, _, fingerprint string) (models.AskResponse, bool) {
	f.key = fingerprint
	return f.answer, f.ok
}

func (f *fakeCache) Save(_ context.Context, _, fingerprint string, answer models.AskResponse) {
	f.key = fingerprint
	f.saved = answer
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func graphContext() models.AskContext {
	return models.AskContext{
		Attributes: map[string]string{"name": "B P Deepak"},
		Conflicts: []models.AskConflict{{
			ConflictID: "c1", Attribute: "dateOfBirth",
			ClaimAID: "claim-a", ClaimAValue: "2004-12-26",
			ClaimBID: "claim-b", ClaimBValue: "2004-12-25",
		}},
		Credentials: []models.AskCredential{{
			ID: "cred-1", Issuer: "Government of India", Type: "Passport",
			ExpirationDate: "2031-04-02", Claims: []models.AskClaim{{Attribute: "fullName", Value: "B P Deepak", Status: "verified"}},
		}},
	}
}

func TestAsk_AnswersChargesOnceAndCaches(t *testing.T) {
	client := &fakeClient{answer: models.AskResponse{Answer: "Keep the 26th.", Provider: "groq"}}
	budget := &fakeBudget{ok: true}
	cache := &fakeCache{}
	service := New(&fakeStore{context: graphContext()}, client, budget, cache, Config{DailyQuota: 5}, quiet())

	got, err := service.Ask(context.Background(), "u1", "which date of birth?", false)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if got.Answer != "Keep the 26th." || client.calls != 1 || budget.calls != 1 {
		t.Errorf("answer %+v, client %d, budget %d", got, client.calls, budget.calls)
	}
	if client.got.Question != "which date of birth?" || len(client.got.Context.Conflicts) != 1 {
		t.Errorf("the question reached the model without its context: %+v", client.got)
	}
	if cache.saved.Answer != "Keep the 26th." {
		t.Error("the answer was not cached")
	}
}

func TestAsk_ServesACachedAnswerWithoutSpendingQuota(t *testing.T) {
	client := &fakeClient{}
	budget := &fakeBudget{ok: true}
	cache := &fakeCache{answer: models.AskResponse{Answer: "cached"}, ok: true}
	service := New(&fakeStore{context: graphContext()}, client, budget, cache, Config{}, quiet())

	got, err := service.Ask(context.Background(), "u1", "same question", false)
	if err != nil || got.Answer != "cached" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if client.calls != 0 || budget.calls != 0 {
		t.Error("a cached answer must cost neither a model call nor a question")
	}
}

func TestAsk_StopsAtTheDailyQuota(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, &fakeClient{}, &fakeBudget{ok: false}, nil, Config{DailyQuota: 1}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?", false); !errors.Is(err, ErrQuota) {
		t.Errorf("error = %v, want ErrQuota", err)
	}
}

func TestAsk_DoesNotChargeForAnAnswerThatFailed(t *testing.T) {
	budget := &fakeBudget{ok: true}
	service := New(&fakeStore{context: graphContext()}, &fakeClient{err: errors.New("provider timed out")}, budget, nil, Config{DailyQuota: 5}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?", false); err == nil {
		t.Fatal("a provider failure must surface")
	}
	if budget.calls != 0 {
		t.Errorf("budget charged %d times for a failed answer, want 0", budget.calls)
	}
}

func TestAsk_DropsProposalsThatNameAClaimItNeverSent(t *testing.T) {
	client := &fakeClient{answer: models.AskResponse{
		Answer: "Use the 26th.",
		Proposals: []models.LinkProposal{
			{Kind: "resolve_conflict", ConflictID: "c1", PreferredClaimID: "claim-a"},
			{Kind: "resolve_conflict", ConflictID: "c1", PreferredClaimID: "claim-invented"},
		},
	}}
	service := New(&fakeStore{context: graphContext()}, client, nil, nil, Config{}, quiet())
	got, err := service.Ask(context.Background(), "u1", "which date of birth?", false)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if len(got.Proposals) != 1 || got.Proposals[0].PreferredClaimID != "claim-a" {
		t.Errorf("proposals = %+v, want only the claim that was in the context", got.Proposals)
	}
}

func TestAsk_AsksAnywayWhenTheQuotaStoreIsDown(t *testing.T) {
	client := &fakeClient{answer: models.AskResponse{Answer: "ok", Provider: "groq"}}
	service := New(&fakeStore{context: graphContext()}, client, &fakeBudget{err: errors.New("redis down")}, nil, Config{}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?", false); err != nil {
		t.Fatalf("Redis trouble must not block the assistant: %v", err)
	}
	if client.calls != 1 {
		t.Error("the question was not asked")
	}
}

func TestAsk_PropagatesAModelFailure(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, &fakeClient{err: errors.New("429")}, nil, nil, Config{}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?", false); err == nil {
		t.Error("want the model's error")
	}
}

func TestAsk_IsOffWithoutAClient(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, nil, nil, nil, Config{}, quiet())
	if service.Enabled() {
		t.Error("Enabled must be false without a client")
	}
	if _, err := service.Ask(context.Background(), "u1", "hello?", false); !errors.Is(err, ErrDisabled) {
		t.Errorf("error = %v, want ErrDisabled", err)
	}
}

func TestFingerprint_TracksTheGraph(t *testing.T) {
	before, err := fingerprint("why?", graphContext(), "model-a", "prompt-1", false)
	if err != nil {
		t.Fatal(err)
	}
	changed := graphContext()
	changed.Attributes["name"] = "Someone Else"
	after, err := fingerprint("why?", changed, "model-a", "prompt-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Error("a changed graph must not reuse an answer")
	}
	same, _ := fingerprint("why?", graphContext(), "model-a", "prompt-1", false)
	if same != before {
		t.Error("the same question on the same graph must hit the cache")
	}
}

func TestFingerprint_TracksTheModelAndPrompt(t *testing.T) {
	// An answer produced by a different model, or by a different prompt, is not an
	// answer to this question any more: the cache key has to move with both.
	base, _ := fingerprint("why?", graphContext(), "model-a", "prompt-1", false)
	otherModel, _ := fingerprint("why?", graphContext(), "model-b", "prompt-1", false)
	otherPrompt, _ := fingerprint("why?", graphContext(), "model-a", "prompt-2", false)
	if base == otherModel {
		t.Error("a model change must not reuse an answer")
	}
	if base == otherPrompt {
		t.Error("a prompt change must not reuse an answer")
	}
}

func TestFingerprint_TracksThePrivacySwitch(t *testing.T) {
	// The same question gets a different answer depending on whether private
	// details were shown, so the two must not share a cache entry.
	hidden, _ := fingerprint("when was I born?", graphContext(), "model-a", "prompt-1", false)
	shown, _ := fingerprint("when was I born?", graphContext(), "model-a", "prompt-1", true)
	if hidden == shown {
		t.Error("revealing private details must not reuse the masked answer")
	}
}

type fixedIdentity struct{ model, prompt string }

func (f fixedIdentity) AssistantIdentity(context.Context) (string, string) { return f.model, f.prompt }

func TestAsk_KeysTheCacheByTheModelAndPrompt(t *testing.T) {
	store := &fakeStore{context: graphContext()}
	cache := &recordingCache{}
	service := New(store, &fakeClient{}, nil, cache, Config{}, quiet()).
		WithIdentity(fixedIdentity{model: "model-a", prompt: "prompt-1"})
	if _, err := service.Ask(context.Background(), "u1", "why?", false); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	first := cache.savedKey

	other := New(store, &fakeClient{}, nil, cache, Config{}, quiet()).
		WithIdentity(fixedIdentity{model: "model-b", prompt: "prompt-1"})
	if _, err := other.Ask(context.Background(), "u1", "why?", false); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if cache.savedKey == first {
		t.Error("a different model must write under a different key")
	}
}

func TestAsk_RefusesAnOversizedQuestion(t *testing.T) {
	client := &fakeClient{}
	service := New(&fakeStore{context: graphContext()}, client, nil, nil, Config{}, quiet())
	long := strings.Repeat("why? ", maxQuestionLen)
	if _, err := service.Ask(context.Background(), "u1", long, false); !errors.Is(err, ErrQuestionTooLong) {
		t.Errorf("error = %v, want ErrQuestionTooLong", err)
	}
	if client.calls != 0 {
		t.Error("an oversized question must not reach the model")
	}
}

type recordingCache struct {
	savedKey string
}

func (c *recordingCache) Load(context.Context, string, string) (models.AskResponse, bool) {
	return models.AskResponse{}, false
}

func (c *recordingCache) Save(_ context.Context, _ string, key string, _ models.AskResponse) {
	c.savedKey = key
}

type limitBudget struct {
	limit int
	ok    bool
}

func (b *limitBudget) Take(_ context.Context, _ string, limit int) (bool, error) {
	b.limit = limit
	return b.ok, nil
}

func TestAsk_TheDemoHasItsOwnBudget(t *testing.T) {
	demo := Config{DailyQuota: 20, DemoUserID: "demo-1", DemoDailyQuota: 60}

	t.Run("the demo gets the wider allowance", func(t *testing.T) {
		budget := &limitBudget{ok: true}
		service := New(&fakeStore{context: graphContext()}, &fakeClient{}, budget, nil, demo, quiet())
		if _, err := service.Ask(context.Background(), "demo-1", "why?", false); err != nil {
			t.Fatalf("Ask: %v", err)
		}
		if budget.limit != 60 {
			t.Errorf("limit = %d, want the demo allowance 60", budget.limit)
		}
	})

	t.Run("a spent demo is resting, not over budget", func(t *testing.T) {
		budget := &limitBudget{ok: false}
		service := New(&fakeStore{context: graphContext()}, &fakeClient{}, budget, nil, demo, quiet())
		_, err := service.Ask(context.Background(), "demo-1", "why?", false)
		if !errors.Is(err, ErrDemoResting) {
			t.Fatalf("error = %v, want ErrDemoResting", err)
		}
		if errors.Is(err, ErrQuota) {
			t.Error("a shared demo must not report the visitor's own budget as spent")
		}
	})

	t.Run("a normal user keeps the per-user limit", func(t *testing.T) {
		budget := &limitBudget{ok: false}
		service := New(&fakeStore{context: graphContext()}, &fakeClient{}, budget, nil, demo, quiet())
		_, err := service.Ask(context.Background(), "someone-else", "why?", false)
		if !errors.Is(err, ErrQuota) {
			t.Fatalf("error = %v, want ErrQuota", err)
		}
		if budget.limit != 20 {
			t.Errorf("limit = %d, want 20", budget.limit)
		}
	})
}
