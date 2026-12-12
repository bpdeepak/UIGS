package graph

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/uigs/pkg/models"
)

// Node is a graph node as returned to API clients.
type Node struct {
	ID         string
	Type       string
	Properties map[string]any
}

// Edge is a graph relationship as returned to API clients.
type Edge struct {
	ID         string
	Type       string
	SourceID   string
	TargetID   string
	Confidence float64
	// PreferredClaimID is set on a resolved CONTRADICTS edge: the claim the user kept.
	PreferredClaimID string
}

// UserGraph is one user's identity graph.
type UserGraph struct {
	Nodes []Node
	Edges []Edge
}

// Conflict is an unresolved CONTRADICTS edge between two claims.
type Conflict struct {
	ID          string
	Attribute   string
	ClaimAID    string
	ClaimAValue string
	ClaimBID    string
	ClaimBValue string
}

// ApplyResult summarises what one event changed in the graph.
type ApplyResult struct {
	Duplicate    bool   // event was already applied, or the user already has this credential
	CredentialID string // node_id of the credential, new or existing
	Claims       int
	Conflicts    int
}

// ExpiringCredential is an active credential that has an expiration date.
type ExpiringCredential struct {
	UserID         string
	CredentialID   string
	ExpirationDate string
}

// Errors returned by ResolveConflict and CheckResolvable.
var (
	ErrConflictNotFound = errors.New("conflict not found")
	ErrNotInConflict    = errors.New("preferred claim is not part of this conflict")
	ErrAlreadyResolved  = errors.New("conflict already resolved")
	// ErrClaimsPending means a decision arrived before the events that create its claims.
	ErrClaimsPending = errors.New("conflict's claims are not in the graph yet")
)

// ConflictRef identifies a conflict and the two claims it links.
type ConflictRef struct {
	ID       string
	ClaimAID string
	ClaimBID string
}

// Store persists the identity graph in Neo4j.
type Store struct {
	driver neo4j.DriverWithContext
	now    func() time.Time
}

// NewStore connects to Neo4j and verifies the connection.
func NewStore(ctx context.Context, uri, user, password string) (*Store, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		return nil, fmt.Errorf("creating neo4j driver: %w", err)
	}
	if err := driver.VerifyConnectivity(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("connecting to neo4j at %s: %w", uri, err)
	}
	return &Store{driver: driver, now: time.Now}, nil
}

// Close releases the driver's connections.
func (s *Store) Close(ctx context.Context) error { return s.driver.Close(ctx) }

// Ping reports whether Neo4j is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.driver.VerifyConnectivity(ctx) }

// EnsureSchema creates indexes and the constraint that makes event replay idempotent.
func (s *Store) EnsureSchema(ctx context.Context) error {
	stmts := []string{
		"CREATE CONSTRAINT credential_event_id IF NOT EXISTS FOR (c:Credential) REQUIRE c.event_id IS UNIQUE",
		"CREATE INDEX claim_attribute IF NOT EXISTS FOR (n:Claim) ON (n.attribute)",
		"CREATE INDEX claim_node_id IF NOT EXISTS FOR (n:Claim) ON (n.node_id)",
		"CREATE INDEX credential_node_id IF NOT EXISTS FOR (n:Credential) ON (n.node_id)",
		"CREATE INDEX fragment_node_id IF NOT EXISTS FOR (n:Fragment) ON (n.node_id)",
		// The unique constraint replaces the old plain index; Neo4j refuses both on one property.
		"DROP INDEX user_node_id IF EXISTS",
		"CREATE CONSTRAINT user_node_id_unique IF NOT EXISTS FOR (u:User) REQUIRE u.node_id IS UNIQUE",
	}
	for _, q := range stmts {
		if _, err := neo4j.ExecuteQuery(ctx, s.driver, q, nil, neo4j.EagerResultTransformer); err != nil {
			return fmt.Errorf("schema statement %q: %w", q, err)
		}
	}
	return nil
}

// Apply writes a decomposed event and its conflicts in a single transaction.
func (s *Store) Apply(ctx context.Context, d Decomposition) (ApplyResult, error) {
	session := s.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	res, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		return applyTx(ctx, tx, d, s.now())
	})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("applying event %s: %w", d.Credential.EventID, err)
	}
	return res.(ApplyResult), nil
}

// ReplaceUserGraph deletes the user's credentials and claims, then applies ds, all
// in one transaction so readers see either the old graph or the new one.
func (s *Store) ReplaceUserGraph(ctx context.Context, userID string, ds []Decomposition) ([]ApplyResult, error) {
	session := s.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	now := s.now()
	res, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		if _, err := tx.Run(ctx, `
			MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(c:Credential)
			OPTIONAL MATCH (c)-[:SUPPORTS]->(cl:Claim)
			DETACH DELETE c, cl`,
			map[string]any{"user_id": userID}); err != nil {
			return nil, fmt.Errorf("clearing graph: %w", err)
		}
		results := make([]ApplyResult, 0, len(ds))
		for _, d := range ds {
			r, err := applyTx(ctx, tx, d, now)
			if err != nil {
				return nil, err
			}
			results = append(results, r)
		}
		return results, nil
	})
	if err != nil {
		return nil, fmt.Errorf("resetting graph of %s: %w", userID, err)
	}
	return res.([]ApplyResult), nil
}

func applyTx(ctx context.Context, tx neo4j.ManagedTransaction, d Decomposition, now time.Time) (ApplyResult, error) {
	// Decided from the date, not left to the scheduler's next tick, so a replay
	// builds the same graph however fast it runs.
	status := "active"
	if IsExpired(d.Credential.ExpirationDate, now) {
		status = "expired"
	}

	// The SET write-locks the user node, so two events for one user apply one after
	// the other and each sees the other's claims when looking for conflicts.
	if _, err := tx.Run(ctx,
		"MERGE (u:User {node_id: $user_id}) ON CREATE SET u.created_at = datetime() SET u.last_event_at = datetime()",
		map[string]any{"user_id": d.UserID}); err != nil {
		return ApplyResult{}, fmt.Errorf("locking user: %w", err)
	}

	existing, err := tx.Run(ctx, `
		MATCH (c:Credential {event_id: $event_id}) RETURN c.node_id AS node_id
		UNION
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(c:Credential {fingerprint: $fingerprint})
		RETURN c.node_id AS node_id`,
		map[string]any{"event_id": d.Credential.EventID, "user_id": d.UserID, "fingerprint": d.Fingerprint()})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("checking for duplicate event: %w", err)
	}
	if existing.Next(ctx) {
		id, _ := existing.Record().Get("node_id")
		return ApplyResult{Duplicate: true, CredentialID: asString(id)}, nil
	}
	if err := existing.Err(); err != nil {
		return ApplyResult{}, fmt.Errorf("checking for duplicate event: %w", err)
	}

	credRes, err := tx.Run(ctx, `
		MATCH (u:User {node_id: $user_id})
		CREATE (c:Credential {
			node_id: $credential_id, event_id: $event_id, fingerprint: $fingerprint, issuer: $issuer, issuer_name: $issuer_name,
			credential_type: $credential_type, issuance_date: $issuance_date,
			expiration_date: $expiration_date, source_type: $source_type,
			issuer_verified: $issuer_verified, status: $status, created_at: datetime()
		})
		CREATE (c)-[:BELONGS_TO {edge_id: $belongs_edge_id, created_at: datetime()}]->(u)
		RETURN c.node_id AS node_id`,
		map[string]any{
			"user_id":         d.UserID,
			"credential_id":   CredentialID(d.Credential.EventID),
			"belongs_edge_id": EdgeID("BELONGS_TO", CredentialID(d.Credential.EventID), d.UserID),
			"event_id":        d.Credential.EventID,
			"fingerprint":     d.Fingerprint(),
			"issuer":          d.Credential.Issuer,
			"issuer_name":     d.Credential.IssuerName,
			"credential_type": d.Credential.Type,
			"issuance_date":   d.Credential.IssuanceDate,
			"expiration_date": d.Credential.ExpirationDate,
			"source_type":     d.Credential.Source,
			"issuer_verified": d.Credential.Source == string(models.SourceTypeOIDC),
			"status":          status,
		})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("creating credential: %w", err)
	}
	credRec, err := credRes.Single(ctx)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("creating credential: %w", err)
	}
	rawCredID, _ := credRec.Get("node_id")
	credID := asString(rawCredID)

	claimParams := make([]map[string]any, len(d.Claims))
	attributes := make([]string, len(d.Claims))
	for i, c := range d.Claims {
		claimID := ClaimID(d.Credential.EventID, c.Attribute)
		claimParams[i] = map[string]any{
			"node_id": claimID, "edge_id": EdgeID("SUPPORTS", credID, claimID),
			"attribute": c.Attribute, "value": c.Value,
		}
		attributes[i] = c.Attribute
	}

	created, err := tx.Run(ctx, `
		MATCH (c:Credential {node_id: $credential_id})
		UNWIND $claims AS claim
		CREATE (cl:Claim {
			node_id: claim.node_id, attribute: claim.attribute, value: claim.value,
			confidence: 1.0, status: $status, created_at: datetime()
		})
		CREATE (c)-[:SUPPORTS {edge_id: claim.edge_id, created_at: datetime()}]->(cl)
		RETURN cl.node_id AS node_id, cl.attribute AS attribute, cl.value AS value`,
		map[string]any{"credential_id": credID, "claims": claimParams, "status": status})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("creating claims: %w", err)
	}
	newClaims, err := collectClaims(ctx, created)
	if err != nil {
		return ApplyResult{}, err
	}

	// Expired claims are no longer evidence, so they neither raise nor receive new conflicts.
	if status == "expired" {
		return ApplyResult{CredentialID: credID, Claims: len(newClaims)}, nil
	}
	same, err := tx.Run(ctx, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(cr:Credential)-[:SUPPORTS]->(c:Claim)
		WHERE c.attribute IN $attributes
		RETURN c.node_id AS node_id, c.attribute AS attribute, c.value AS value,
		       coalesce(c.status, 'active') AS status, coalesce(cr.expiration_date, '') AS expiration_date`,
		map[string]any{"user_id": d.UserID, "attributes": attributes})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("loading claims with matching attributes: %w", err)
	}
	evidence, err := collectEvidence(ctx, same)
	if err != nil {
		return ApplyResult{}, err
	}
	existingClaims := activeEvidence(evidence, now)

	pairs := FindConflicts(newClaims, existingClaims)
	if len(pairs) > 0 {
		pairParams := make([]map[string]any, len(pairs))
		for i, p := range pairs {
			pairParams[i] = map[string]any{
				"edge_id": ConflictID(p.NewID, p.ExistingID),
				"new_id":  p.NewID, "existing_id": p.ExistingID, "attribute": p.Attribute,
			}
		}
		if _, err := tx.Run(ctx, `
			UNWIND $pairs AS p
			MATCH (a:Claim {node_id: p.new_id}), (b:Claim {node_id: p.existing_id})
			CREATE (a)-[:CONTRADICTS {
				edge_id: p.edge_id, attribute: p.attribute, confidence: 1.0,
				resolved: false, created_at: datetime()
			}]->(b)`,
			map[string]any{"pairs": pairParams}); err != nil {
			return ApplyResult{}, fmt.Errorf("creating CONTRADICTS edges: %w", err)
		}
	}

	return ApplyResult{CredentialID: credID, Claims: len(newClaims), Conflicts: len(pairs)}, nil
}

func collectEvidence(ctx context.Context, result neo4j.ResultWithContext) ([]evidenceClaim, error) {
	var rows []evidenceClaim
	for result.Next(ctx) {
		m := result.Record().AsMap()
		rows = append(rows, evidenceClaim{
			StoredClaim:    StoredClaim{NodeID: asString(m["node_id"]), Attribute: asString(m["attribute"]), Value: asString(m["value"])},
			Status:         asString(m["status"]),
			ExpirationDate: asString(m["expiration_date"]),
		})
	}
	if err := result.Err(); err != nil {
		return nil, fmt.Errorf("reading claim rows: %w", err)
	}
	return rows, nil
}

func collectClaims(ctx context.Context, result neo4j.ResultWithContext) ([]StoredClaim, error) {
	var claims []StoredClaim
	for result.Next(ctx) {
		rec := result.Record()
		id, _ := rec.Get("node_id")
		attr, _ := rec.Get("attribute")
		val, _ := rec.Get("value")
		claims = append(claims, StoredClaim{NodeID: asString(id), Attribute: asString(attr), Value: asString(val)})
	}
	if err := result.Err(); err != nil {
		return nil, fmt.Errorf("reading claim rows: %w", err)
	}
	return claims, nil
}

// UserGraph returns the user node, everything that belongs to it, the claims
// those credentials support, and every edge between those nodes (CONTRADICTS included).
func (s *Store) UserGraph(ctx context.Context, userID string) (UserGraph, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (u:User {node_id: $user_id})
		OPTIONAL MATCH (n)-[:BELONGS_TO]->(u)
		OPTIONAL MATCH (n)-[:SUPPORTS]->(cl:Claim)
		WITH u, collect(DISTINCT n) AS owned, collect(DISTINCT cl) AS claims
		WITH [u] + owned + claims AS nodes
		UNWIND nodes AS a
		OPTIONAL MATCH (a)-[r]->(b) WHERE b IN nodes
		RETURN nodes, collect(DISTINCT r) AS edges`,
		map[string]any{"user_id": userID}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return UserGraph{}, fmt.Errorf("loading graph for user %s: %w", userID, err)
	}
	if len(res.Records) == 0 {
		return UserGraph{Nodes: []Node{}, Edges: []Edge{}}, nil
	}

	rec := res.Records[0]
	rawNodes, _ := rec.Get("nodes")
	rawEdges, _ := rec.Get("edges")

	g := UserGraph{Nodes: []Node{}, Edges: []Edge{}}
	idByElement := map[string]string{}
	for _, v := range asSlice(rawNodes) {
		n, ok := v.(neo4j.Node)
		if !ok {
			continue
		}
		node := toNode(n)
		idByElement[n.ElementId] = node.ID
		g.Nodes = append(g.Nodes, node)
	}
	for _, v := range asSlice(rawEdges) {
		r, ok := v.(neo4j.Relationship)
		if !ok {
			continue
		}
		id := asString(r.Props["edge_id"])
		if id == "" {
			id = r.ElementId // edges written by the old Python engine may lack edge_id
		}
		g.Edges = append(g.Edges, Edge{
			ID:               id,
			Type:             r.Type,
			SourceID:         idByElement[r.StartElementId],
			TargetID:         idByElement[r.EndElementId],
			Confidence:       confidence(r.Props["confidence"]),
			PreferredClaimID: asString(r.Props["preferred_claim_id"]),
		})
	}
	return g, nil
}

// NodeByID returns one node from the user's own graph, or nil if the user has
// no such node; another user's node looks exactly like a missing one.
func (s *Store) NodeByID(ctx context.Context, userID, nodeID string) (*Node, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (u:User {node_id: $user_id})
		OPTIONAL MATCH (o)-[:BELONGS_TO]->(u)
		OPTIONAL MATCH (o)-[:SUPPORTS]->(cl:Claim)
		WITH [u] + collect(DISTINCT o) + collect(DISTINCT cl) AS nodes
		UNWIND nodes AS n
		WITH n WHERE n.node_id = $node_id
		RETURN n LIMIT 1`,
		map[string]any{"user_id": userID, "node_id": nodeID}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("loading node %s: %w", nodeID, err)
	}
	if len(res.Records) == 0 {
		return nil, nil
	}
	raw, _ := res.Records[0].Get("n")
	n, ok := raw.(neo4j.Node)
	if !ok {
		return nil, errors.New("unexpected value for node")
	}
	node := toNode(n)
	return &node, nil
}

// Conflicts lists a user's unresolved conflicts, each exactly once. A conflict with an
// expired claim is left out: expired claims are no longer evidence (see applyTx).
func (s *Store) Conflicts(ctx context.Context, userID string) ([]Conflict, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(:Credential)-[:SUPPORTS]->(a:Claim)-[r:CONTRADICTS]->(b:Claim)
		WHERE coalesce(r.resolved, false) = false
		  AND coalesce(a.status, 'active') <> 'expired' AND coalesce(b.status, 'active') <> 'expired'
		RETURN DISTINCT r.edge_id AS id, elementId(r) AS element_id, a.attribute AS attribute,
		       a.node_id AS a_id, a.value AS a_value, b.node_id AS b_id, b.value AS b_value
		ORDER BY attribute`,
		map[string]any{"user_id": userID}, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("loading conflicts for user %s: %w", userID, err)
	}
	out := make([]Conflict, 0, len(res.Records))
	for _, rec := range res.Records {
		m := rec.AsMap()
		if !IsSingleValued(asString(m["attribute"])) {
			continue // recorded before conflicts were limited to single-valued facts
		}
		id := asString(m["id"])
		if id == "" {
			id = asString(m["element_id"])
		}
		out = append(out, Conflict{
			ID:          id,
			Attribute:   asString(m["attribute"]),
			ClaimAID:    asString(m["a_id"]),
			ClaimAValue: asString(m["a_value"]),
			ClaimBID:    asString(m["b_id"]),
			ClaimBValue: asString(m["b_value"]),
		})
	}
	return out, nil
}

// ResolveConflict marks one of the user's conflicts resolved in favour of one of
// its two claims. It is a compare-and-set: of two concurrent calls, the second
// gets ErrAlreadyResolved instead of silently overwriting the first choice.
func (s *Store) ResolveConflict(ctx context.Context, userID, conflictID, preferredClaimID string) error {
	session := s.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		return nil, resolveTx(ctx, tx, userID, conflictID, preferredClaimID)
	})
	if err != nil {
		return fmt.Errorf("resolving conflict %s: %w", conflictID, err)
	}
	return nil
}

func resolveTx(ctx context.Context, tx neo4j.ManagedTransaction, userID, conflictID, preferred string) error {
	// Writing lock_token takes the edge's write lock before `resolved` is read, so the
	// read below cannot be stale.
	locked, err := tx.Run(ctx, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(:Credential)-[:SUPPORTS]->(a:Claim)-[r:CONTRADICTS]->(b:Claim)
		WHERE r.edge_id = $conflict_id OR elementId(r) = $conflict_id
		WITH DISTINCT r, a, b
		SET r.lock_token = randomUUID()
		RETURN elementId(r) AS element_id, a.node_id AS a_id, b.node_id AS b_id`,
		map[string]any{"user_id": userID, "conflict_id": conflictID})
	if err != nil {
		return err
	}
	if !locked.Next(ctx) {
		if err := locked.Err(); err != nil {
			return err
		}
		return ErrConflictNotFound
	}
	m := locked.Record().AsMap()
	if preferred != asString(m["a_id"]) && preferred != asString(m["b_id"]) {
		return ErrNotInConflict
	}

	state, err := tx.Run(ctx,
		"MATCH ()-[r]->() WHERE elementId(r) = $element_id RETURN coalesce(r.resolved, false) AS resolved",
		map[string]any{"element_id": m["element_id"]})
	if err != nil {
		return err
	}
	stateRec, err := state.Single(ctx)
	if err != nil {
		return err
	}
	if resolved, _ := stateRec.Get("resolved"); resolved == true {
		return ErrAlreadyResolved
	}

	_, err = tx.Run(ctx, `
		MATCH ()-[r]->() WHERE elementId(r) = $element_id
		SET r.resolved = true, r.preferred_claim_id = $preferred, r.resolved_at = datetime()`,
		map[string]any{"element_id": m["element_id"], "preferred": preferred})
	return err
}

// CheckResolvable reports whether the user may resolve the conflict in favour of
// preferred, without changing anything.
func (s *Store) CheckResolvable(ctx context.Context, userID, conflictID, preferred string) (ConflictRef, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(:Credential)-[:SUPPORTS]->(a:Claim)-[r:CONTRADICTS]->(b:Claim)
		WHERE r.edge_id = $conflict_id OR elementId(r) = $conflict_id
		RETURN DISTINCT coalesce(r.edge_id, elementId(r)) AS id, a.node_id AS a_id, b.node_id AS b_id,
		       coalesce(r.resolved, false) AS resolved`,
		map[string]any{"user_id": userID, "conflict_id": conflictID}, neo4j.EagerResultTransformer)
	if err != nil {
		return ConflictRef{}, fmt.Errorf("checking conflict %s: %w", conflictID, err)
	}
	if len(res.Records) == 0 {
		return ConflictRef{}, ErrConflictNotFound
	}
	m := res.Records[0].AsMap()
	ref := ConflictRef{ID: asString(m["id"]), ClaimAID: asString(m["a_id"]), ClaimBID: asString(m["b_id"])}
	if preferred != ref.ClaimAID && preferred != ref.ClaimBID {
		return ConflictRef{}, ErrNotInConflict
	}
	if m["resolved"] == true {
		return ConflictRef{}, ErrAlreadyResolved
	}
	return ref, nil
}

// ApplyDecision applies a recorded decision idempotently. changed is false when
// the conflict was already resolved, or no longer exists although its claims do
// (for example a claim expired before a rebuild, so the conflict never re-formed).
func (s *Store) ApplyDecision(ctx context.Context, userID string, d models.Decision) (bool, error) {
	err := s.ResolveConflict(ctx, userID, d.ConflictID, d.PreferredClaimID)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrAlreadyResolved):
		return false, nil
	case errors.Is(err, ErrNotInConflict):
		return false, fmt.Errorf("%w: %v", ErrInvalidEvent, err)
	case !errors.Is(err, ErrConflictNotFound):
		return false, err
	}
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (:User {node_id: $user_id})<-[:BELONGS_TO]-(:Credential)-[:SUPPORTS]->(c:Claim)
		WHERE c.node_id IN [$a, $b]
		RETURN count(DISTINCT c) AS n`,
		map[string]any{"user_id": userID, "a": d.ClaimAID, "b": d.ClaimBID}, neo4j.EagerResultTransformer)
	if err != nil {
		return false, fmt.Errorf("checking claims of conflict %s: %w", d.ConflictID, err)
	}
	if n, _ := res.Records[0].Get("n"); n != int64(2) {
		return false, ErrClaimsPending
	}
	// Both claims exist but never conflicted (e.g. one expired before replay): nothing to resolve.
	return false, nil
}

// ExpireCredential marks a credential and its claims expired. It returns false
// if the credential no longer exists (for example after the graph was wiped).
func (s *Store) ExpireCredential(ctx context.Context, credentialID string) (bool, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (c:Credential {node_id: $credential_id})
		SET c.status = 'expired', c.expired_at = datetime()
		WITH c
		OPTIONAL MATCH (c)-[:SUPPORTS]->(cl:Claim)
		SET cl.status = 'expired'
		RETURN count(DISTINCT c) AS updated`,
		map[string]any{"credential_id": credentialID}, neo4j.EagerResultTransformer)
	if err != nil {
		return false, fmt.Errorf("expiring credential %s: %w", credentialID, err)
	}
	updated, _ := res.Records[0].Get("updated")
	n, _ := updated.(int64)
	return n > 0, nil
}

// ExpiringCredentials lists active credentials that carry an expiration date,
// so the scheduler can rebuild its queue after Redis was flushed.
func (s *Store) ExpiringCredentials(ctx context.Context) ([]ExpiringCredential, error) {
	res, err := neo4j.ExecuteQuery(ctx, s.driver, `
		MATCH (c:Credential)-[:BELONGS_TO]->(u:User)
		WHERE coalesce(c.expiration_date, '') <> '' AND coalesce(c.status, 'active') <> 'expired'
		RETURN u.node_id AS user_id, c.node_id AS credential_id, c.expiration_date AS expiration_date`,
		nil, neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, fmt.Errorf("listing expiring credentials: %w", err)
	}
	out := make([]ExpiringCredential, 0, len(res.Records))
	for _, rec := range res.Records {
		m := rec.AsMap()
		out = append(out, ExpiringCredential{
			UserID:         asString(m["user_id"]),
			CredentialID:   asString(m["credential_id"]),
			ExpirationDate: asString(m["expiration_date"]),
		})
	}
	return out, nil
}

func toNode(n neo4j.Node) Node {
	typ := "Unknown"
	if len(n.Labels) > 0 {
		typ = n.Labels[0]
	}
	return Node{ID: asString(n.Props["node_id"]), Type: typ, Properties: jsonProps(n.Props)}
}

// jsonProps converts Neo4j temporal values into strings so they serialise cleanly.
func jsonProps(props map[string]any) map[string]any {
	out := make(map[string]any, len(props))
	for k, v := range props {
		switch t := v.(type) {
		case time.Time:
			out[k] = t.Format(time.RFC3339Nano)
		case fmt.Stringer:
			out[k] = t.String()
		default:
			out[k] = v
		}
	}
	return out
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func confidence(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int64:
		return float64(t)
	default:
		return 1.0
	}
}
