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
		Credentials: []string{"cred-1"},
	}
}

func TestAsk_AnswersChargesOnceAndCaches(t *testing.T) {
	client := &fakeClient{answer: models.AskResponse{Answer: "Keep the 26th.", Provider: "groq"}}
	budget := &fakeBudget{ok: true}
	cache := &fakeCache{}
	service := New(&fakeStore{context: graphContext()}, client, budget, cache, Config{DailyQuota: 5}, quiet())

	got, err := service.Ask(context.Background(), "u1", "which date of birth?")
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

	got, err := service.Ask(context.Background(), "u1", "same question")
	if err != nil || got.Answer != "cached" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if client.calls != 0 || budget.calls != 0 {
		t.Error("a cached answer must cost neither a model call nor a question")
	}
}

func TestAsk_StopsAtTheDailyQuota(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, &fakeClient{}, &fakeBudget{ok: false}, nil, Config{DailyQuota: 1}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?"); !errors.Is(err, ErrQuota) {
		t.Errorf("error = %v, want ErrQuota", err)
	}
}

func TestAsk_DoesNotChargeForAnAnswerThatFailed(t *testing.T) {
	budget := &fakeBudget{ok: true}
	service := New(&fakeStore{context: graphContext()}, &fakeClient{err: errors.New("provider timed out")}, budget, nil, Config{DailyQuota: 5}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?"); err == nil {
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
	got, err := service.Ask(context.Background(), "u1", "which date of birth?")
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
	if _, err := service.Ask(context.Background(), "u1", "hello?"); err != nil {
		t.Fatalf("Redis trouble must not block the assistant: %v", err)
	}
	if client.calls != 1 {
		t.Error("the question was not asked")
	}
}

func TestAsk_PropagatesAModelFailure(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, &fakeClient{err: errors.New("429")}, nil, nil, Config{}, quiet())
	if _, err := service.Ask(context.Background(), "u1", "hello?"); err == nil {
		t.Error("want the model's error")
	}
}

func TestAsk_IsOffWithoutAClient(t *testing.T) {
	service := New(&fakeStore{context: graphContext()}, nil, nil, nil, Config{}, quiet())
	if service.Enabled() {
		t.Error("Enabled must be false without a client")
	}
	if _, err := service.Ask(context.Background(), "u1", "hello?"); !errors.Is(err, ErrDisabled) {
		t.Errorf("error = %v, want ErrDisabled", err)
	}
}

func TestFingerprint_TracksTheGraph(t *testing.T) {
	before, err := fingerprint("why?", graphContext())
	if err != nil {
		t.Fatal(err)
	}
	changed := graphContext()
	changed.Attributes["name"] = "Someone Else"
	after, err := fingerprint("why?", changed)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Error("a changed graph must not reuse an answer")
	}
	same, _ := fingerprint("why?", graphContext())
	if same != before {
		t.Error("the same question on the same graph must hit the cache")
	}
}

func TestAsk_RefusesAnOversizedQuestion(t *testing.T) {
	client := &fakeClient{}
	service := New(&fakeStore{context: graphContext()}, client, nil, nil, Config{}, quiet())
	long := strings.Repeat("why? ", maxQuestionLen)
	if _, err := service.Ask(context.Background(), "u1", long); !errors.Is(err, ErrQuestionTooLong) {
		t.Errorf("error = %v, want ErrQuestionTooLong", err)
	}
	if client.calls != 0 {
		t.Error("an oversized question must not reach the model")
	}
}
