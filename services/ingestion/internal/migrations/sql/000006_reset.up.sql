-- RESET events replace the demo account's graph; the audit log keeps them so replay can follow.
ALTER TABLE ingestion_events DROP CONSTRAINT IF EXISTS ingestion_events_source_type_check;
ALTER TABLE ingestion_events ADD CONSTRAINT ingestion_events_source_type_check
    CHECK (source_type IN ('VC', 'OIDC', 'MANUAL', 'DECISION', 'RESET'));
