package graph

import (
	"errors"
	"sort"
	"strings"

	"github.com/uigs/pkg/models"
)

// Errors returned by the link queries and mutations.
var (
	// ErrLinkNotFound means one of the two credentials is not in the caller's graph.
	ErrLinkNotFound = errors.New("link pair not found")
	// ErrLinkAlreadyDecided means the user already confirmed or rejected this pair.
	ErrLinkAlreadyDecided = errors.New("link already decided")
)

// LinkableCredential is one of a user's credentials, reduced to what link scoring
// needs: its claims and the provenance that helps tell two people apart.
type LinkableCredential struct {
	ID           string
	Issuer       string
	IssuanceDate string
	Attributes   map[string]string
}

// LinkSuggestion is a scored pair of credentials the user can confirm or reject.
// Score is the model's probability that both describe the same person, and
// Contributions says which features moved it.
type LinkSuggestion struct {
	PairID        string
	SourceID      string
	TargetID      string
	Score         float64
	Contributions []models.LinkContribution
}

// LinkCandidate is a pair worth asking the scorer about.
type LinkCandidate struct {
	PairID   string
	SourceID string
	TargetID string
	Left     models.LinkSide
	Right    models.LinkSide
	// Shared counts the attribute values the two credentials agree on; the pairs
	// with the most in common are scored first when there are more than fit.
	Shared int
}

// MaxCandidateCredentials bounds the pairwise loop: 64 credentials is at most 2016
// comparisons, which keeps a pathological graph from turning one query into
// millions of them. Credentials beyond the cap wait for a later pass.
const MaxCandidateCredentials = 64

// LinkRef names a pair after both credentials were checked to belong to the caller.
type LinkRef struct {
	SourceID string
	TargetID string
}

// Sorted puts the pair in one order, so "a then b" and "b then a" are the same pair
// and cannot become two edges.
func (r LinkRef) Sorted() LinkRef {
	if r.TargetID < r.SourceID {
		return LinkRef{SourceID: r.TargetID, TargetID: r.SourceID}
	}
	return r
}

// Candidates builds the pairs worth scoring: credentials that share at least one
// attribute value and that the user has not already answered, best first.
//
// A pair with nothing in common cannot score, so it is never sent: that keeps the
// request bounded as a user's graph grows.
func Candidates(creds []LinkableCredential, decided map[string]bool, limit int) []LinkCandidate {
	sorted := make([]LinkableCredential, len(creds))
	copy(sorted, creds)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	if len(sorted) > MaxCandidateCredentials {
		sorted = sorted[:MaxCandidateCredentials]
	}

	values := make([]map[string]bool, len(sorted))
	for i, cred := range sorted {
		set := make(map[string]bool, len(cred.Attributes))
		for attribute, value := range cred.Attributes {
			if strings.TrimSpace(value) == "" {
				continue
			}
			set[canonicalAttribute(attribute)+"\x00"+NormalizeValue(value)] = true
		}
		values[i] = set
	}

	var out []LinkCandidate
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			pairID := LinkPairID(sorted[i].ID, sorted[j].ID)
			if decided[pairID] {
				continue
			}
			shared := 0
			for value := range values[i] {
				if values[j][value] {
					shared++
				}
			}
			if shared == 0 {
				continue
			}
			out = append(out, LinkCandidate{
				PairID:   pairID,
				SourceID: sorted[i].ID,
				TargetID: sorted[j].ID,
				Left:     side(sorted[i]),
				Right:    side(sorted[j]),
				Shared:   shared,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Shared != out[j].Shared {
			return out[i].Shared > out[j].Shared
		}
		return out[i].PairID < out[j].PairID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Pairs turns candidates into the request the scorer expects.
func Pairs(candidates []LinkCandidate) []models.LinkPair {
	out := make([]models.LinkPair, len(candidates))
	for i, c := range candidates {
		out[i] = models.LinkPair{PairID: c.PairID, Left: c.Left, Right: c.Right}
	}
	return out
}

// Suggestions keeps the pairs that scored at or above threshold, best first, and
// returns at most limit of them. Scores for pairs the caller did not send are ignored.
// Suggestions keeps the pairs the scorer marked as worth suggesting. The scorer owns
// that decision: it also holds back pairs whose evidence is thin, and re-applying the
// threshold here would put them back.
func Suggestions(scores []models.LinkScore, candidates []LinkCandidate, limit int) []LinkSuggestion {
	byID := make(map[string]LinkCandidate, len(candidates))
	for _, c := range candidates {
		byID[c.PairID] = c
	}
	out := make([]LinkSuggestion, 0, len(scores))
	for _, score := range scores {
		candidate, ok := byID[score.PairID]
		if !ok || !score.AboveThreshold {
			continue
		}
		out = append(out, LinkSuggestion{
			PairID:        candidate.PairID,
			SourceID:      candidate.SourceID,
			TargetID:      candidate.TargetID,
			Score:         score.Score,
			Contributions: score.Contributions,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].PairID < out[j].PairID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func side(cred LinkableCredential) models.LinkSide {
	return models.LinkSide{Attributes: cred.Attributes, Issuer: cred.Issuer, IssuanceDate: cred.IssuanceDate}
}

// canonicalAttribute folds the spelling variants of one attribute together
// (given_name, givenName) the way conflict detection does.
func canonicalAttribute(attribute string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(attribute))
}
