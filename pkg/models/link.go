package models

// LinkPair is one candidate pair of credentials for the intelligence service to score.
type LinkPair struct {
	PairID string   `json:"pair_id"`
	Left   LinkSide `json:"left"`
	Right  LinkSide `json:"right"`
}

// LinkSide is one credential as the scorer sees it: its claims, flattened, plus
// where the credential came from.
type LinkSide struct {
	Attributes   map[string]string `json:"attributes"`
	Issuer       string            `json:"issuer,omitempty"`
	IssuanceDate string            `json:"issuance_date,omitempty"`
}

// LinkScore is the scorer's verdict on one pair. Contributions explain the score:
// how much each feature moved it, as a share of the explanation.
type LinkScore struct {
	PairID         string             `json:"pair_id"`
	Score          float64            `json:"score"`
	AboveThreshold bool               `json:"above_threshold"`
	Contributions  []LinkContribution `json:"contributions"`
}

// LinkContribution is one feature's share of a score.
type LinkContribution struct {
	Feature string  `json:"feature"`
	Value   float64 `json:"value"`
	Weight  float64 `json:"weight"`
}

// LinkDecision is a user's answer to a suggested link: confirmed means the two
// credentials describe the same person. It is recorded as an audit event, so a
// rebuilt graph keeps the answer and the offline trainer can use it as a label.
type LinkDecision struct {
	SourceID  string `json:"source_id"`
	TargetID  string `json:"target_id"`
	Confirmed bool   `json:"confirmed"`
}

// LinkProposal is a change the identity assistant suggests but does not make.
type LinkProposal struct {
	Kind             string `json:"kind"`
	ConflictID       string `json:"conflict_id,omitempty"`
	PreferredClaimID string `json:"preferred_claim_id,omitempty"`
	Note             string `json:"note,omitempty"`
}

// AskContext is the graph slice sent with an assistant question. The intelligence
// service holds no database connection, so it only sees what is sent here.
type AskContext struct {
	Attributes  map[string]string `json:"attributes"`
	Conflicts   []AskConflict     `json:"conflicts"`
	Credentials []AskCredential   `json:"credentials"`
}

// AskCredential is one credential as the assistant needs it: what it is, who issued
// it, when it stops being valid, and what it claims. Expired credentials are included
// on purpose, because "which of my credentials is out of date?" has no answer
// without them.
type AskCredential struct {
	ID             string     `json:"id"`
	Issuer         string     `json:"issuer,omitempty"`
	Type           string     `json:"type,omitempty"`
	ExpirationDate string     `json:"expiration_date,omitempty"`
	Expired        bool       `json:"expired"`
	Claims         []AskClaim `json:"claims,omitempty"`
}

// AskClaim is one attribute a credential states.
type AskClaim struct {
	Attribute string `json:"attribute"`
	Value     string `json:"value"`
	Status    string `json:"status,omitempty"`
}

// AskConflict is one unresolved conflict, as the assistant needs to see it. The claim
// ids travel with the values: a proposal has to name a claim that exists, and the
// model cannot invent one it was never shown.
type AskConflict struct {
	ConflictID  string `json:"conflict_id"`
	Attribute   string `json:"attribute"`
	ClaimAID    string `json:"claim_a_id"`
	ClaimAValue string `json:"claim_a_value"`
	ClaimBID    string `json:"claim_b_id"`
	ClaimBValue string `json:"claim_b_value"`
}

// AskRequest is one question about a graph slice.
type AskRequest struct {
	Question string     `json:"question"`
	Context  AskContext `json:"context"`
	// RevealPrivate is the visitor's "show private details" choice. When it is false
	// the assistant must not put a masked value in its answer.
	RevealPrivate bool `json:"reveal_private"`
}

// AskResponse is the assistant's answer, with any change it proposes.
type AskResponse struct {
	Answer    string         `json:"answer"`
	Provider  string         `json:"provider"`
	Proposals []LinkProposal `json:"proposals"`
}
