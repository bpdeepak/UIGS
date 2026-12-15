package graph

import (
	"context"
	"fmt"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/uigs/pkg/models"
)

// linkEdgeKinds are the edges that record a user's answer to a suggestion. A pair
// carrying either is never suggested again.
var linkEdgeKinds = []string{"CONFIRMED_SAME", "LINK_REJECTED"}

// LinkableCredentials returns the user's credentials with their active claims, so
// the scorer can compare them. Expired claims are left out: they are no longer
// evidence of anything.
func (s *Store) LinkableCredentials(ctx context.Context, userID string) ([]LinkableCredential, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(c:Credential)
		OPTIONAL MATCH (c)-[:SUPPORTS]->(cl:Claim)
		WITH c, collect(CASE WHEN cl IS NULL OR coalesce(cl.status, 'active') = 'expired' THEN null ELSE cl END) AS claims
		RETURN c.node_id AS id, coalesce(c.issuer, '') AS issuer,
		       coalesce(c.issuance_date, '') AS issuance_date,
		       [claim IN claims WHERE claim IS NOT NULL | {attribute: claim.attribute, value: claim.value}] AS claims
		ORDER BY id`,
		map[string]any{"user_id": userID}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("loading credentials of %s: %w", userID, err)
	}
	out := make([]LinkableCredential, 0, len(res.Records))
	for _, rec := range res.Records {
		m := rec.AsMap()
		cred := LinkableCredential{
			ID:           asString(m["id"]),
			Issuer:       asString(m["issuer"]),
			IssuanceDate: asString(m["issuance_date"]),
			Attributes:   map[string]string{},
		}
		for _, raw := range asSlice(m["claims"]) {
			claim, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			cred.Attributes[asString(claim["attribute"])] = asString(claim["value"])
		}
		out = append(out, cred)
	}
	return out, nil
}

// DecidedLinks returns the pairs the user has already confirmed or rejected, keyed
// by LinkPairID, so they are not suggested again.
func (s *Store) DecidedLinks(ctx context.Context, userID string) (map[string]bool, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(a:Credential)-[r]-(b:Credential)
		WHERE type(r) IN $kinds
		RETURN DISTINCT a.node_id AS source, b.node_id AS target`,
		map[string]any{"user_id": userID, "kinds": linkEdgeKinds}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("loading decided links of %s: %w", userID, err)
	}
	decided := make(map[string]bool, len(res.Records))
	for _, rec := range res.Records {
		m := rec.AsMap()
		decided[LinkPairID(asString(m["source"]), asString(m["target"]))] = true
	}
	return decided, nil
}

// SaveLinkSuggestions replaces the user's LIKELY_SAME edges with the current
// suggestions, in one transaction: the graph shows exactly what the scorer last said.
func (s *Store) SaveLinkSuggestions(ctx context.Context, userID string, suggestions []LinkSuggestion) error {
	session := s.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		if _, err := tx.Run(ctx, `
			MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(:Credential)-[r:LIKELY_SAME]->(:Credential)
			DELETE r`,
			map[string]any{"user_id": userID}); err != nil {
			return nil, fmt.Errorf("clearing suggestions: %w", err)
		}
		if len(suggestions) == 0 {
			return nil, nil
		}
		params := make([]map[string]any, len(suggestions))
		for i, suggestion := range suggestions {
			params[i] = map[string]any{
				"source": suggestion.SourceID, "target": suggestion.TargetID,
				"edge_id":    EdgeID("LIKELY_SAME", suggestion.SourceID, suggestion.TargetID),
				"confidence": suggestion.Score,
			}
		}
		if _, err := tx.Run(ctx, `
			UNWIND $suggestions AS suggestion
			MATCH (a:Credential {node_id: suggestion.source}), (b:Credential {node_id: suggestion.target})
			MERGE (a)-[r:LIKELY_SAME {edge_id: suggestion.edge_id}]->(b)
			SET r.confidence = suggestion.confidence, r.updated_at = datetime()`,
			map[string]any{"suggestions": params}); err != nil {
			return nil, fmt.Errorf("writing suggestions: %w", err)
		}
		return nil, nil
	})
	if err != nil {
		return fmt.Errorf("saving suggestions for %s: %w", userID, err)
	}
	return nil
}

// CheckLink reports whether the caller may answer this pair: both credentials must
// be in their graph and the pair must be undecided.
func (s *Store) CheckLink(ctx context.Context, userID, sourceID, targetID string) (LinkRef, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(a:Credential {node_id: $source})
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(b:Credential {node_id: $target})
		OPTIONAL MATCH (a)-[r]-(b)
		WHERE type(r) IN $kinds
		RETURN a.node_id AS source, b.node_id AS target, count(r) AS decided`,
		map[string]any{"user_id": userID, "source": sourceID, "target": targetID, "kinds": linkEdgeKinds},
		neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return LinkRef{}, fmt.Errorf("checking link %s-%s: %w", sourceID, targetID, err)
	}
	if len(res.Records) == 0 {
		return LinkRef{}, ErrLinkNotFound
	}
	m := res.Records[0].AsMap()
	if decided, _ := m["decided"].(int64); decided > 0 {
		return LinkRef{}, ErrLinkAlreadyDecided
	}
	return LinkRef{SourceID: asString(m["source"]), TargetID: asString(m["target"])}.Sorted(), nil
}

// The two answers differ only in the edge they write, so each is a fixed query
// rather than an edge type spliced into one.
const confirmLinkQuery = `
	MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(a:Credential {node_id: $source})
	MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(b:Credential {node_id: $target})
	OPTIONAL MATCH (a)-[existing:CONFIRMED_SAME {edge_id: $edge_id}]->(b)
	WITH a, b, existing IS NOT NULL AS existed
	MERGE (a)-[r:CONFIRMED_SAME {edge_id: $edge_id}]->(b)
	ON CREATE SET r.confirmed_at = datetime(), r.confidence = 1.0
	WITH a, b, existed
	OPTIONAL MATCH (a)-[old:LIKELY_SAME]-(b)
	DELETE old
	RETURN existed`

const rejectLinkQuery = `
	MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(a:Credential {node_id: $source})
	MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(b:Credential {node_id: $target})
	OPTIONAL MATCH (a)-[existing:LINK_REJECTED {edge_id: $edge_id}]->(b)
	WITH a, b, existing IS NOT NULL AS existed
	MERGE (a)-[r:LINK_REJECTED {edge_id: $edge_id}]->(b)
	ON CREATE SET r.rejected_at = datetime()
	WITH a, b, existed
	OPTIONAL MATCH (a)-[old:LIKELY_SAME]-(b)
	DELETE old
	RETURN existed`

// ApplyLinkDecision records the user's answer in the graph: CONFIRMED_SAME when they
// confirmed the pair, LINK_REJECTED when they did not. It is idempotent, so a replayed
// event leaves the graph unchanged.
func (s *Store) ApplyLinkDecision(ctx context.Context, userID string, d models.LinkDecision) (bool, error) {
	kind, query := "LINK_REJECTED", rejectLinkQuery
	if d.Confirmed {
		kind, query = "CONFIRMED_SAME", confirmLinkQuery
	}
	ref := LinkRef{SourceID: d.SourceID, TargetID: d.TargetID}.Sorted()
	res, err := neo4j.ExecuteQuery(ctx, s.driver, query,
		map[string]any{
			"user_id": userID, "source": ref.SourceID, "target": ref.TargetID,
			"edge_id": EdgeID(kind, ref.SourceID, ref.TargetID),
		}, neo4j.EagerResultTransformer)
	if err != nil {
		return false, fmt.Errorf("recording link decision: %w", err)
	}
	if len(res.Records) == 0 {
		return false, nil // a credential is no longer in the graph: nothing to change
	}
	existed, _ := res.Records[0].Get("existed")
	return existed != true, nil
}

// AssistantCredentials returns every credential the user has, with its issuer, type,
// expiry and claims. Unlike LinkableCredentials it keeps expired claims and expired
// credentials: "which of my credentials is out of date?" is a question about exactly
// those.
func (s *Store) AssistantCredentials(ctx context.Context, userID string) ([]models.AskCredential, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(c:Credential)
		OPTIONAL MATCH (c)-[:SUPPORTS]->(cl:Claim)
		RETURN c.node_id AS id, coalesce(c.issuer_name, '') AS issuer_name,
		       coalesce(c.issuer, '') AS issuer, coalesce(c.credential_type, '') AS type,
		       coalesce(c.expiration_date, '') AS expiration_date, coalesce(c.status, 'active') AS status,
		       [claim IN collect(CASE WHEN cl IS NULL THEN null ELSE
		           {attribute: cl.attribute, value: cl.value, status: coalesce(cl.status, 'active')} END)
		        WHERE claim IS NOT NULL] AS claims
		ORDER BY id`,
		map[string]any{"user_id": userID}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("loading assistant credentials of %s: %w", userID, err)
	}
	now := s.now()
	out := make([]models.AskCredential, 0, len(res.Records))
	for _, rec := range res.Records {
		m := rec.AsMap()
		expiry := asString(m["expiration_date"])
		// The issuer's display name is what a person recognises; the DID is the fallback.
		issuer := asString(m["issuer_name"])
		if issuer == "" {
			issuer = asString(m["issuer"])
		}
		cred := models.AskCredential{
			ID:             asString(m["id"]),
			Issuer:         issuer,
			Type:           asString(m["type"]),
			ExpirationDate: expiry,
			Expired:        asString(m["status"]) == "expired" || IsExpired(expiry, now),
		}
		for _, raw := range asSlice(m["claims"]) {
			claim, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			cred.Claims = append(cred.Claims, models.AskClaim{
				Attribute: asString(claim["attribute"]),
				Value:     asString(claim["value"]),
				Status:    asString(claim["status"]),
			})
		}
		out = append(out, cred)
	}
	return out, nil
}

// AssistantContext builds the graph slice an assistant question needs: one value per
// attribute, the open conflicts, and the credentials with their expiry. The assistant
// holds no database connection, so this is all it ever sees.
func (s *Store) AssistantContext(ctx context.Context, userID string) (models.AskContext, error) {
	creds, err := s.AssistantCredentials(ctx, userID)
	if err != nil {
		return models.AskContext{}, err
	}
	out := models.AskContext{
		Attributes:  map[string]string{},
		Conflicts:   []models.AskConflict{},
		Credentials: make([]models.AskCredential, 0, len(creds)),
	}
	// One value per attribute, chosen the same way on every call, so a repeated
	// question maps to the same cached answer. A live credential's value wins over an
	// expired one's: what a credential no longer says should not be the headline.
	chosen := map[string]string{}
	fromExpired := map[string]bool{}
	for _, cred := range creds {
		out.Credentials = append(out.Credentials, cred)
		for _, claim := range cred.Claims {
			current, seen := chosen[claim.Attribute]
			if !seen || (fromExpired[claim.Attribute] && !cred.Expired) {
				chosen[claim.Attribute] = claim.Value
				fromExpired[claim.Attribute] = cred.Expired
			} else if fromExpired[claim.Attribute] == cred.Expired && claim.Value < current {
				chosen[claim.Attribute] = claim.Value
			}
		}
	}
	for attribute, value := range chosen {
		out.Attributes[attribute] = value
	}
	conflicts, err := s.Conflicts(ctx, userID)
	if err != nil {
		return models.AskContext{}, err
	}
	for _, conflict := range conflicts {
		out.Conflicts = append(out.Conflicts, models.AskConflict{
			ConflictID: conflict.ID, Attribute: conflict.Attribute,
			ClaimAID: conflict.ClaimAID, ClaimAValue: conflict.ClaimAValue,
			ClaimBID: conflict.ClaimBID, ClaimBValue: conflict.ClaimBValue,
		})
	}
	return out, nil
}
