package links

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/uigs/graph-engine/internal/decisions"
	"github.com/uigs/graph-engine/internal/graph"
	"github.com/uigs/graph-engine/internal/intelclient"
	"github.com/uigs/pkg/models"
)

type fakeStore struct {
	creds     []graph.LinkableCredential
	decided   map[string]bool
	ref       graph.LinkRef
	checkErr  error
	saveErr   error
	applyErr  error
	saved     []graph.LinkSuggestion
	applied   []models.LinkDecision
	saveCalls int
}

func (f *fakeStore) LinkableCredentials(context.Context, string) ([]graph.LinkableCredential, error) {
	return f.creds, nil
}

func (f *fakeStore) DecidedLinks(context.Context, string) (map[string]bool, error) {
	return f.decided, nil
}

func (f *fakeStore) CheckLink(context.Context, string, string, string) (graph.LinkRef, error) {
	return f.ref, f.checkErr
}

func (f *fakeStore) SaveLinkSuggestions(_ context.Context, _ string, s []graph.LinkSuggestion) error {
	f.saveCalls++
	f.saved = s
	return f.saveErr
}

func (f *fakeStore) ApplyLinkDecision(_ context.Context, _ string, d models.LinkDecision) (bool, error) {
	f.applied = append(f.applied, d)
	return true, f.applyErr
}

type fakeScorer struct {
	result    intelclient.ScoreResult
	err       error
	gotPairs  []models.LinkPair
	gotThresh float64
	calls     int
}

func (f *fakeScorer) Score(_ context.Context, pairs []models.LinkPair, threshold float64) (intelclient.ScoreResult, error) {
	f.calls++
	f.gotPairs, f.gotThresh = pairs, threshold
	return f.result, f.err
}

type fakeLabels struct {
	err   error
	got   models.LinkDecision
	calls int
}

func (f *fakeLabels) RecordLink(_ context.Context, _ string, d models.LinkDecision) error {
	f.calls++
	f.got = d
	return f.err
}

type fakeCache struct {
	suggestions []graph.LinkSuggestion
	at          time.Time
	ok          bool
	saved       []graph.LinkSuggestion
	invalidated int
}

func (f *fakeCache) Load(context.Context, string) ([]graph.LinkSuggestion, time.Time, bool) {
	return f.suggestions, f.at, f.ok
}

func (f *fakeCache) Save(_ context.Context, _ string, s []graph.LinkSuggestion, _ time.Time) {
	f.saved = s
}

func (f *fakeCache) Invalidate(context.Context, string) { f.invalidated++ }

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func sharedCredentials() []graph.LinkableCredential {
	return []graph.LinkableCredential{
		{ID: "c1", Attributes: map[string]string{"email": "a@example.com"}},
		{ID: "c2", Attributes: map[string]string{"email": "a@example.com"}},
	}
}

func TestSuggest_ScoresWritesAndReturnsTheBest(t *testing.T) {
	store := &fakeStore{creds: sharedCredentials()}
	scorer := &fakeScorer{result: intelclient.ScoreResult{Model: "xgboost", Scores: []models.LinkScore{
		{PairID: graph.LinkPairID("c1", "c2"), Score: 0.93, AboveThreshold: true, Contributions: []models.LinkContribution{{Feature: "email_match", Value: 1, Weight: 1}}},
	}}}
	service := New(store, scorer, nil, nil, Config{Threshold: 0.6}, quietLogger())

	got, err := service.Suggest(context.Background(), "u1", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Score != 0.93 || got[0].SourceID != "c1" {
		t.Fatalf("suggestions = %+v", got)
	}
	if len(scorer.gotPairs) != 1 || scorer.gotThresh != 0.6 {
		t.Errorf("scorer got %d pairs at threshold %v", len(scorer.gotPairs), scorer.gotThresh)
	}
	if store.saveCalls != 1 || len(store.saved) != 1 {
		t.Errorf("the graph was not updated: %d calls, %d suggestions", store.saveCalls, len(store.saved))
	}
}

// fakeInvalidator records the users whose cached graph was dropped.
type fakeInvalidator struct{ users []string }

func (f *fakeInvalidator) Invalidate(_ context.Context, userID string) {
	f.users = append(f.users, userID)
}

func scoredPair() *fakeScorer {
	return &fakeScorer{result: intelclient.ScoreResult{Model: "xgboost", Scores: []models.LinkScore{
		{PairID: graph.LinkPairID("c1", "c2"), Score: 0.93, AboveThreshold: true},
	}}}
}

// Writing the LIKELY_SAME edges changes the graph the graph view is served from, and
// that view is cached per user: without this the panel shows a suggestion the graph
// does not have until the cached copy expires.
func TestSuggest_DropsTheCachedGraphAfterItWritesEdges(t *testing.T) {
	inv := &fakeInvalidator{}
	service := New(&fakeStore{creds: sharedCredentials()}, scoredPair(), nil, nil, Config{Threshold: 0.6}, quietLogger()).
		WithInvalidator(inv)

	if _, err := service.Suggest(context.Background(), "u1", 10); err != nil {
		t.Fatal(err)
	}
	if len(inv.users) != 1 || inv.users[0] != "u1" {
		t.Fatalf("invalidated %v, want exactly u1", inv.users)
	}
}

// A failed write leaves the graph as it was, so there is nothing to invalidate: dropping
// the cache would only cost a Neo4j read.
func TestSuggest_KeepsTheCachedGraphWhenTheWriteFails(t *testing.T) {
	inv := &fakeInvalidator{}
	store := &fakeStore{creds: sharedCredentials(), saveErr: errors.New("neo4j unreachable")}
	service := New(store, scoredPair(), nil, nil, Config{Threshold: 0.6}, quietLogger()).WithInvalidator(inv)

	if _, err := service.Suggest(context.Background(), "u1", 10); err != nil {
		t.Fatal(err)
	}
	if len(inv.users) != 0 {
		t.Fatalf("invalidated %v after a failed write", inv.users)
	}
}

// A decision changes two caches: the suggestions list, where the pair is now answered,
// and the graph, whose edges moved. Both are dropped once, in the service, so a caller
// that is not the resolver cannot drop one and forget the other.
func TestConfirm_DropsBothCachesOnce(t *testing.T) {
	store := &fakeStore{ref: graph.LinkRef{SourceID: "c1", TargetID: "c2"}}
	cache := &fakeCache{}
	inv := &fakeInvalidator{}
	service := New(store, scoredPair(), &fakeLabels{}, cache, Config{Threshold: 0.6}, quietLogger()).WithInvalidator(inv)

	ok, err := service.Confirm(context.Background(), "u1", "c2", "c1")
	if !ok || err != nil {
		t.Fatalf("Confirm = %v, %v", ok, err)
	}
	if cache.invalidated != 1 {
		t.Errorf("the suggestions cache was dropped %d times, want 1", cache.invalidated)
	}
	if len(inv.users) != 1 || inv.users[0] != "u1" {
		t.Errorf("the graph cache was dropped %v, want exactly u1", inv.users)
	}
}

func TestSuggest_ServesAFreshCachedAnswer(t *testing.T) {
	cache := &fakeCache{suggestions: []graph.LinkSuggestion{{PairID: "p1", SourceID: "c1", TargetID: "c2", Score: 0.9}}, at: time.Now(), ok: true}
	scorer := &fakeScorer{}
	service := New(&fakeStore{}, scorer, nil, cache, Config{Threshold: 0.6, FreshFor: time.Hour}, quietLogger())

	got, err := service.Suggest(context.Background(), "u1", 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if scorer.calls != 0 {
		t.Error("a fresh cache entry must not reach the scorer")
	}
}

func TestSuggest_FallsBackToTheLastAnswerWhenScoringFails(t *testing.T) {
	cache := &fakeCache{
		suggestions: []graph.LinkSuggestion{{PairID: "p1", Score: 0.8}},
		at:          time.Now().Add(-time.Hour),
		ok:          true,
	}
	service := New(&fakeStore{creds: sharedCredentials()}, &fakeScorer{err: errors.New("connection refused")}, nil, cache,
		Config{Threshold: 0.6, FreshFor: time.Minute}, quietLogger())

	got, err := service.Suggest(context.Background(), "u1", 10)
	if err != nil {
		t.Fatalf("a sleeping scorer must not fail the query: %v", err)
	}
	if len(got) != 1 || got[0].Score != 0.8 {
		t.Errorf("got %+v, want the previous suggestions", got)
	}
}

func TestSuggest_ReturnsNothingWhenScoringFailsWithNoCache(t *testing.T) {
	service := New(&fakeStore{creds: sharedCredentials()}, &fakeScorer{err: errors.New("timeout")}, nil, nil,
		Config{Threshold: 0.6}, quietLogger())
	got, err := service.Suggest(context.Background(), "u1", 10)
	if err != nil || len(got) != 0 {
		t.Errorf("got %+v, err %v, want an empty list and no error", got, err)
	}
}

func TestSuggest_IsOffWithoutAScorer(t *testing.T) {
	service := New(&fakeStore{creds: sharedCredentials()}, nil, nil, nil, Config{}, quietLogger())
	if service.Enabled() {
		t.Error("Enabled must be false without a scorer")
	}
	if got, err := service.Suggest(context.Background(), "u1", 10); got != nil || err != nil {
		t.Errorf("got %+v, err %v", got, err)
	}
}

func TestConfirm_RecordsTheAnswerThenAppliesIt(t *testing.T) {
	store := &fakeStore{ref: graph.LinkRef{SourceID: "c1", TargetID: "c2"}}
	labels := &fakeLabels{}
	cache := &fakeCache{}
	service := New(store, &fakeScorer{}, labels, cache, Config{}, quietLogger())

	ok, err := service.Confirm(context.Background(), "u1", "c1", "c2")
	if !ok || err != nil {
		t.Fatalf("Confirm = %v, %v", ok, err)
	}
	if labels.calls != 1 || !labels.got.Confirmed {
		t.Errorf("the label was not recorded: %+v", labels.got)
	}
	if len(store.applied) != 1 || !store.applied[0].Confirmed {
		t.Errorf("the graph was not updated: %+v", store.applied)
	}
	if cache.invalidated != 1 {
		t.Error("the cached suggestions must be dropped after an answer")
	}
}

func TestConfirm_MapsTheOutcomes(t *testing.T) {
	tests := []struct {
		name     string
		checkErr error
		labelErr error
		applyErr error
		wantOK   bool
		wantErr  error
	}{
		{"not in the graph", graph.ErrLinkNotFound, nil, nil, false, graph.ErrLinkNotFound},
		{"already answered", nil, decisions.ErrAlreadyDecided, nil, false, graph.ErrLinkAlreadyDecided},
		{"ingestion down", nil, errors.New("502"), nil, false, nil},
		{"apply failed but recorded", nil, nil, errors.New("neo4j down"), true, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{ref: graph.LinkRef{SourceID: "c1", TargetID: "c2"}, checkErr: tc.checkErr, applyErr: tc.applyErr}
			service := New(store, &fakeScorer{}, &fakeLabels{err: tc.labelErr}, nil, Config{}, quietLogger())
			ok, err := service.Reject(context.Background(), "u1", "c1", "c2")
			if ok != tc.wantOK {
				t.Errorf("ok = %v, want %v", ok, tc.wantOK)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("error = %v, want %v", err, tc.wantErr)
				}
			} else if tc.name == "ingestion down" && err == nil {
				t.Error("an unrecorded answer must not be reported as saved")
			}
		})
	}
}

func TestSuggest_StoresABoundedList(t *testing.T) {
	// A scorer that says yes to everything must not put an unbounded list in Redis
	// or in the graph.
	scores := make([]models.LinkScore, 0, 80)
	var creds []graph.LinkableCredential
	for i := 0; i < 12; i++ {
		creds = append(creds, graph.LinkableCredential{ID: fmt.Sprintf("c%02d", i), Attributes: map[string]string{"email": "same@example.com"}})
	}
	for i := 0; i < 80; i++ {
		scores = append(scores, models.LinkScore{PairID: fmt.Sprintf("p%02d", i), Score: 0.9, AboveThreshold: true})
	}
	store := &fakeStore{creds: creds}
	cache := &fakeCache{}
	service := New(store, &fakeScorer{result: intelclient.ScoreResult{Scores: scores}}, nil, cache, Config{Threshold: 0.6}, quietLogger())

	got, err := service.Suggest(context.Background(), "u1", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.saved) > maxStoredSuggestions {
		t.Errorf("stored %d suggestions, want at most %d", len(store.saved), maxStoredSuggestions)
	}
	if len(cache.saved) > maxStoredSuggestions {
		t.Errorf("cached %d suggestions, want at most %d", len(cache.saved), maxStoredSuggestions)
	}
	if len(got) > maxStoredSuggestions {
		t.Errorf("returned %d suggestions, want at most %d", len(got), maxStoredSuggestions)
	}
}

// answeringLabels mimics the primary key on (user_id, source_id, target_id): exactly
// one of several concurrent answers can be recorded.
type answeringLabels struct {
	mu       sync.Mutex
	recorded map[string]bool
}

func (a *answeringLabels) RecordLink(_ context.Context, _ string, d models.LinkDecision) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := d.SourceID + "|" + d.TargetID
	if a.recorded[key] {
		return decisions.ErrAlreadyDecided
	}
	a.recorded[key] = true
	return nil
}

func TestDecide_OnlyOneAnswerWinsUnderConcurrency(t *testing.T) {
	labels := &answeringLabels{recorded: map[string]bool{}}
	service := New(&fakeStore{ref: graph.LinkRef{SourceID: "c1", TargetID: "c2"}}, &fakeScorer{}, labels, nil, Config{}, quietLogger())

	const attempts = 8
	var wg sync.WaitGroup
	results := make([]bool, attempts)
	errs := make([]error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				results[i], errs[i] = service.Confirm(context.Background(), "u1", "c1", "c2")
			} else {
				results[i], errs[i] = service.Reject(context.Background(), "u1", "c1", "c2")
			}
		}(i)
	}
	wg.Wait()

	wins := 0
	for i := range results {
		if results[i] {
			wins++
			continue
		}
		if !errors.Is(errs[i], graph.ErrLinkAlreadyDecided) {
			t.Errorf("attempt %d: error = %v, want ErrLinkAlreadyDecided", i, errs[i])
		}
	}
	if wins != 1 {
		t.Errorf("%d answers were accepted, want exactly 1", wins)
	}
}

func TestSuggest_ReturnsNothingWhenTheCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := &fakeStore{creds: sharedCredentials()}
	service := New(store, &fakeScorer{err: context.Canceled}, nil, nil, Config{Threshold: 0.6}, quietLogger())
	got, err := service.Suggest(ctx, "u1", 10)
	if err != nil || len(got) != 0 {
		t.Errorf("got %+v, err %v; a cancelled request must read as an empty list", got, err)
	}
}
