-- Lossy: RESET events must go before the old constraint can return.
DELETE FROM outbox WHERE event_id IN (SELECT event_id FROM ingestion_events WHERE source_type = 'RESET');
DELETE FROM ingestion_events WHERE source_type = 'RESET';
ALTER TABLE ingestion_events DROP CONSTRAINT IF EXISTS ingestion_events_source_type_check;
ALTER TABLE ingestion_events ADD CONSTRAINT ingestion_events_source_type_check
    CHECK (source_type IN ('VC', 'OIDC', 'MANUAL', 'DECISION'));
