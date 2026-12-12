DROP TABLE IF EXISTS conflict_decisions;
DELETE FROM outbox WHERE event_id IN (SELECT event_id FROM ingestion_events WHERE source_type = 'DECISION');
DELETE FROM ingestion_events WHERE source_type = 'DECISION';
ALTER TABLE ingestion_events DROP CONSTRAINT IF EXISTS ingestion_events_source_type_check;
ALTER TABLE ingestion_events ADD CONSTRAINT ingestion_events_source_type_check
    CHECK (source_type IN ('VC', 'OIDC', 'MANUAL'));
