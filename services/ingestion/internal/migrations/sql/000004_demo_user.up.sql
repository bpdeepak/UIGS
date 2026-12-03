-- The demo account used by "Try the demo" and by local development without login.
-- No password: it can only be entered through the demo endpoint.
INSERT INTO users (user_id, username, email, display_name)
VALUES ('a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11', 'demo@uigs.dev', 'demo@uigs.dev', 'Demo User')
ON CONFLICT DO NOTHING;
