import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { json, mockApi, renderInDashboard } from '@/test/utils';
import { LAST_VISIT_KEY, readLastVisit } from '@/lib/since-last-visit';
import { SinceLastVisit } from './SinceLastVisit';

const activity = {
  events: [
    { event_id: 'a', source_type: 'VC', raw_payload: {}, created_at: '2026-12-14T12:00:00Z' },
    { event_id: 'b', source_type: 'DECISION', raw_payload: {}, created_at: '2026-12-14T13:00:00Z' },
    { event_id: 'c', source_type: 'OIDC', raw_payload: {}, created_at: '2026-12-14T14:00:00Z' },
  ],
};

afterEach(() => window.localStorage.clear());

describe('SinceLastVisit', () => {
  it('says what changed since the stored visit', async () => {
    window.localStorage.setItem(LAST_VISIT_KEY, '2026-12-14T10:00:00Z');
    mockApi({ '/api/v1/events': () => json(200, activity) });
    renderInDashboard(<SinceLastVisit />);

    expect(await screen.findByText(/2 credentials added, 1 conflict settled/)).toBeTruthy();
  });

  it('shows nothing on a first visit', async () => {
    mockApi({});
    const { container } = renderInDashboard(<SinceLastVisit />);
    await new Promise((resolve) => setTimeout(resolve, 30));
    expect(container.textContent).toBe('');
  });

  it('shows nothing when the graph has not changed', async () => {
    window.localStorage.setItem(LAST_VISIT_KEY, '2026-12-14T20:00:00Z');
    mockApi({ '/api/v1/events': () => json(200, activity) });
    const { container } = renderInDashboard(<SinceLastVisit />);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(container.textContent).toBe('');
  });

  it('moves the baseline when the visitor acknowledges it', async () => {
    window.localStorage.setItem(LAST_VISIT_KEY, '2026-12-14T10:00:00Z');
    mockApi({ '/api/v1/events': () => json(200, activity) });
    renderInDashboard(<SinceLastVisit />);

    await userEvent.click(await screen.findByRole('button', { name: 'Got it' }));

    expect(screen.queryByText(/credentials added/)).toBeNull();
    expect(readLastVisit()).not.toBe('2026-12-14T10:00:00Z');
  });
  it('writes a baseline on the first visit, so the next one has something to compare', async () => {
    mockApi({});
    renderInDashboard(<SinceLastVisit />);
    await new Promise((resolve) => setTimeout(resolve, 30));
    // Nothing used to write this except the "Got it" button, so the line could never
    // appear on a return visit.
    expect(readLastVisit()).not.toBeNull();
  });
});
