import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { graphOf, json, mockApi, renderInDashboard } from '@/test/utils';
import { DashboardView } from './DashboardView';

// The graph canvas needs a real canvas, which jsdom does not have. This test is
// about the refresh notice, so the canvas is stubbed out.
vi.mock('@/components/graph/GraphCanvas', () => ({ GraphCanvas: () => null }));

const graph = graphOf([
  {
    id: 'cred',
    issuer: 'Acme Corp',
    claims: [
      ['c1', 'name', 'John Doe'],
      ['c2', 'position', 'Engineer'],
    ],
  },
]);

describe('DashboardView', () => {
  it('says a refresh failed instead of silently showing the last check', async () => {
    // The retest broke the network and clicked Refresh: the request failed and the
    // page showed nothing at all, so a dead refresh looked like a working one.
    let asked = 0;
    mockApi(
      {
        'graphql:identityGraph': () => {
          asked += 1;
          return asked === 1 ? json(200, { data: { identityGraph: graph } }) : Promise.reject(new TypeError('Failed to fetch'));
        },
        '/api/v1/events': () => json(200, { events: [], count: 0 }),
      },
      graph,
    );
    renderInDashboard(<DashboardView />);
    expect(await screen.findByRole('article', { name: 'Employment from Acme Corp' })).toBeTruthy();

    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Could not refresh');
    expect(alert.textContent).toContain('last successful check');
    // The last good graph stays on screen: a failed refresh is not a blank page.
    expect(screen.getByRole('article', { name: 'Employment from Acme Corp' })).toBeTruthy();
  });

  it('shows no refresh warning when the refresh worked', async () => {
    mockApi({ '/api/v1/events': () => json(200, { events: [], count: 0 }) }, graph);
    renderInDashboard(<DashboardView />);
    expect(await screen.findByRole('article', { name: 'Employment from Acme Corp' })).toBeTruthy();

    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });
});
