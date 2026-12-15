import { describe, expect, it } from 'vitest';
import { formatVisit, summariseSince, summariseText } from './since-last-visit';
import type { AuditEvent } from './api-client';

const event = (source_type: AuditEvent['source_type'], created_at: string): AuditEvent => ({
  event_id: `${source_type}-${created_at}`,
  source_type,
  raw_payload: {},
  created_at,
});

const since = '2026-12-14T10:00:00Z';

describe('summariseSince', () => {
  it('counts what happened after the last visit', () => {
    const summary = summariseSince(
      [event('VC', '2026-12-14T11:00:00Z'), event('DECISION', '2026-12-14T12:00:00Z'), event('VC', '2026-12-14T09:00:00Z')],
      since,
    );
    expect(summary).toMatchObject({ credentialsAdded: 1, conflictsSettled: 1, reset: false, total: 2 });
  });

  it('is empty when nothing happened', () => {
    expect(summariseSince([event('VC', '2026-12-14T09:00:00Z')], since)).toBeNull();
  });

  it('says the graph was replaced when a reset came after the last visit', () => {
    const summary = summariseSince([event('RESET', '2026-12-14T11:00:00Z'), event('VC', '2026-12-14T11:30:00Z')], since);
    expect(summary?.reset).toBe(true);
    expect(summariseText(summary!)).toBe('Your graph was replaced with a fresh set of sample credentials');
  });

  it('ignores a baseline it cannot parse', () => {
    expect(summariseSince([event('VC', '2026-12-14T11:00:00Z')], 'not a date')).toBeNull();
  });
});

describe('summariseText', () => {
  it('counts one thing without a plural', () => {
    expect(summariseText({ since, credentialsAdded: 1, conflictsSettled: 0, reset: false, total: 1 })).toBe(
      '1 credential added',
    );
  });

  it('lists both kinds of change', () => {
    expect(summariseText({ since, credentialsAdded: 2, conflictsSettled: 1, reset: false, total: 3 })).toBe(
      '2 credentials added, 1 conflict settled',
    );
  });
});

describe('formatVisit', () => {
  it('names the day of the previous visit', () => {
    expect(formatVisit('2026-12-15T10:00:00Z')).toMatch(/^(Monday|Tuesday),? 15 December$/);
  });
});
