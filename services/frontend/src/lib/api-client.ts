/**
 * Ingestion service: sessions and credential upload.
 */
import { getJSON, postJSON, publicJSON } from './http';

export interface IngestRequest {
  source_type: 'VC' | 'OIDC' | 'MANUAL';
  payload: Record<string, unknown>;
}

export interface IngestResponse {
  event_id: string;
  /** "accepted" for a new credential, "duplicate" when this exact one is already stored. */
  status: string;
  message?: string;
}

export interface Me {
  user_id: string;
  email?: string;
  display_name?: string;
}

export function ingestCredential(data: IngestRequest, idempotencyKey?: string): Promise<IngestResponse> {
  return postJSON<IngestResponse>(
    '/api/v1/ingest',
    data,
    idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : undefined,
  );
}

/**
 * A stable key for one credential's content.
 *
 * Uploading the same file twice used to be accepted twice and then silently
 * dropped by the graph, so the page said "added" and the graph never changed.
 * With this key the second upload is answered as a duplicate and the page can say
 * so. The same file always hashes to the same key, and a different one never does.
 */
export async function credentialKey(payload: Record<string, unknown>): Promise<string> {
  const bytes = new TextEncoder().encode(JSON.stringify(payload));
  const digest = await crypto.subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(digest))
    .map((byte) => byte.toString(16).padStart(2, '0'))
    .join('');
}

export function signInDemo(): Promise<unknown> {
  return publicJSON('/api/v1/auth/demo', {});
}

export interface Account {
  email: string;
  password: string;
  display_name?: string;
}

export function signIn(account: Account): Promise<unknown> {
  return publicJSON('/api/v1/auth/login', account);
}

export function register(account: Account): Promise<unknown> {
  return publicJSON('/api/v1/auth/register', account);
}

export function fetchProviders(): Promise<{ google: boolean; demo: boolean }> {
  return publicJSON('/api/v1/auth/providers');
}

export function signOut(): Promise<unknown> {
  return postJSON('/api/v1/auth/logout');
}

export function fetchMe(): Promise<Me> {
  return getJSON<Me>('/api/v1/auth/me');
}

/** Starts the sleeping graph engine early so it is awake by the time the dashboard asks for data. */
export function wakeGraphEngine(): void {
  fetch('/api/graph/health').catch(() => undefined);
}

export interface AuditEvent {
  event_id: string;
  source_type: 'VC' | 'OIDC' | 'MANUAL' | 'DECISION' | 'LINK' | 'RESET';
  raw_payload: unknown;
  created_at: string;
}

/** The newest 100 entries of the caller's audit log. */
export async function fetchActivity(): Promise<AuditEvent[]> {
  return (await getJSON<{ events: AuditEvent[] }>('/api/v1/events')).events;
}
