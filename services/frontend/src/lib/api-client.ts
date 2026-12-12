/**
 * Ingestion service: sessions and credential upload.
 */
import { getJSON, postJSON } from './http';

export interface IngestRequest {
  source_type: 'VC' | 'OIDC' | 'MANUAL';
  payload: Record<string, unknown>;
}

export interface IngestResponse {
  event_id: string;
  status: string;
}

export interface Me {
  user_id: string;
  email?: string;
  display_name?: string;
}

export function ingestCredential(data: IngestRequest): Promise<IngestResponse> {
  return postJSON<IngestResponse>('/api/v1/ingest', data);
}

export function signInDemo(): Promise<unknown> {
  return postJSON('/api/v1/auth/demo');
}

export function signOut(): Promise<unknown> {
  return postJSON('/api/v1/auth/logout').catch(() => undefined);
}

export function fetchMe(): Promise<Me> {
  return getJSON<Me>('/api/v1/auth/me');
}

/** Starts the sleeping graph engine early so it is awake by the time the dashboard asks for data. */
export function wakeGraphEngine(): void {
  fetch('/api/graph/health').catch(() => undefined);
}
