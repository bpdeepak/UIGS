import type { AuditEvent } from './api-client';

/** Where the last visit is kept. Only a timestamp, nothing about the visitor. */
export const LAST_VISIT_KEY = 'uigs-last-visit';

export interface VisitSummary {
  /** When the previous visit was, as an ISO timestamp. */
  since: string;
  credentialsAdded: number;
  conflictsSettled: number;
  /** A demo reset replaces the whole graph, so the other counts no longer describe it. */
  reset: boolean;
  total: number;
}

const count = (events: AuditEvent[], types: AuditEvent['source_type'][]) =>
  events.filter((event) => types.includes(event.source_type)).length;

/**
 * What changed in the graph since the visitor last looked.
 *
 * The audit log is the only source: a count here is a count of events, never an
 * estimate. After a demo reset the earlier events describe a graph that no longer
 * exists, so the summary says the graph was replaced instead of adding them up.
 */
export function summariseSince(events: AuditEvent[], since: string): VisitSummary | null {
  const sinceTime = Date.parse(since);
  if (Number.isNaN(sinceTime)) return null;

  const after = events.filter((event) => {
    const at = Date.parse(event.created_at);
    return Number.isFinite(at) && at > sinceTime;
  });
  if (after.length === 0) return null;

  const reset = after.some((event) => event.source_type === 'RESET');
  const credentialsAdded = count(after, ['VC', 'OIDC']);
  const conflictsSettled = count(after, ['DECISION']);

  return { since, credentialsAdded, conflictsSettled, reset, total: after.length };
}

/** "2 credentials added, 1 conflict settled", in the order they matter. */
export function summariseText(summary: VisitSummary): string {
  if (summary.reset) return 'Your graph was replaced with a fresh set of sample credentials';
  const parts: string[] = [];
  if (summary.credentialsAdded > 0) {
    parts.push(`${summary.credentialsAdded} credential${summary.credentialsAdded === 1 ? '' : 's'} added`);
  }
  if (summary.conflictsSettled > 0) {
    parts.push(`${summary.conflictsSettled} conflict${summary.conflictsSettled === 1 ? '' : 's'} settled`);
  }
  return parts.join(', ');
}

const listeners = new Set<() => void>();

/** For useSyncExternalStore: the stored timestamp is outside React. */
export function subscribeLastVisit(onChange: () => void): () => void {
  listeners.add(onChange);
  const onStorage = (event: StorageEvent) => {
    if (event.key === LAST_VISIT_KEY) onChange();
  };
  window.addEventListener('storage', onStorage);
  return () => {
    listeners.delete(onChange);
    window.removeEventListener('storage', onStorage);
  };
}

export function lastVisitSnapshot(): string | null {
  return readLastVisit();
}

/** The server has no storage, so the first render has no baseline. */
export function lastVisitServerSnapshot(): null {
  return null;
}

export function readLastVisit(): string | null {
  try {
    return window.localStorage.getItem(LAST_VISIT_KEY);
  } catch {
    return null;
  }
}

/**
 * Moves the baseline to now. Deliberately does not notify: the line on screen
 * keeps describing the visit it was computed for, and the next visit reads the
 * new baseline.
 */
export function markVisited(at: Date = new Date()): void {
  try {
    window.localStorage.setItem(LAST_VISIT_KEY, at.toISOString());
  } catch {
    // Private mode: the summary simply appears again next time.
  }
}

/** "Tuesday, 15 December" for the line that names the previous visit. */
export function formatVisit(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return new Intl.DateTimeFormat('en-GB', { weekday: 'long', day: 'numeric', month: 'long' }).format(date);
}
