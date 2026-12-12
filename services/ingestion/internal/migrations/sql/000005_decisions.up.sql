-- Conflict resolutions are audit events too, so a graph rebuilt by replay keeps them.
ALTER TABLE ingestion_events DROP CONSTRAINT IF EXISTS ingestion_events_source_type_check;
ALTER TABLE ingestion_events ADD CONSTRAINT ingestion_events_source_type_check
    CHECK (source_type IN ('VC', 'OIDC', 'MANUAL', 'DECISION'));

-- The primary key makes the first decision for a conflict the only one, even under concurrent clicks.
CREATE TABLE IF NOT EXISTS conflict_decisions (
    user_id            UUID NOT NULL REFERENCES users(user_id),
    conflict_id        TEXT NOT NULL,
    preferred_claim_id TEXT NOT NULL,
    event_id           UUID NOT NULL REFERENCES ingestion_events(event_id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, conflict_id)
);
