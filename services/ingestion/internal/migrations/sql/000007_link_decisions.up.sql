-- A user's answer to a suggested link is an audit event too: it survives a graph
-- rebuild, and it is the label the link scorer is retrained on.
ALTER TABLE ingestion_events DROP CONSTRAINT IF EXISTS ingestion_events_source_type_check;
ALTER TABLE ingestion_events ADD CONSTRAINT ingestion_events_source_type_check
    CHECK (source_type IN ('VC', 'OIDC', 'MANUAL', 'DECISION', 'RESET', 'LINK'));

-- The primary key makes the first answer for a pair the only one, even when two tabs
-- click at once. Ids are stored in sorted order so a pair has one row whichever way
-- round it is sent.
CREATE TABLE IF NOT EXISTS link_decisions (
    user_id    UUID NOT NULL REFERENCES users(user_id),
    source_id  TEXT NOT NULL,
    target_id  TEXT NOT NULL,
    confirmed  BOOLEAN NOT NULL,
    event_id   UUID NOT NULL REFERENCES ingestion_events(event_id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, source_id, target_id)
);
