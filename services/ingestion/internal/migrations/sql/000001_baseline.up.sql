-- Same schema init.sql created, written to be safe on databases that already have it.
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

CREATE TABLE IF NOT EXISTS users (
    user_id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    username VARCHAR(255) UNIQUE NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    email VARCHAR(255) UNIQUE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS ingestion_events (
    event_id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    user_id UUID NOT NULL REFERENCES users(user_id),
    source_type VARCHAR(50) NOT NULL CHECK (source_type IN ('VC', 'OIDC', 'MANUAL')),
    raw_payload JSONB NOT NULL,
    checksum VARCHAR(64) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    CONSTRAINT valid_payload CHECK (raw_payload IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS idx_ingestion_events_user_id ON ingestion_events(user_id);
CREATE INDEX IF NOT EXISTS idx_ingestion_events_source_type ON ingestion_events(source_type);
CREATE INDEX IF NOT EXISTS idx_ingestion_events_created_at ON ingestion_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ingestion_events_payload ON ingestion_events USING GIN (raw_payload);

CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE TRIGGER update_users_updated_at
    BEFORE UPDATE ON users
    FOR EACH ROW
    EXECUTE FUNCTION update_updated_at_column();
