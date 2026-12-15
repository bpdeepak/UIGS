import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { graphOf, json, mockApi, renderInDashboard, sent } from '@/test/utils';
import type { Conflict } from '@/types/graph';
import { ConflictsView } from './ConflictsView';

const graph = graphOf([
  { id: 'uni', issuer: 'Example University', claims: [['u-email', 'email', 'john@uni.edu'], ['u-dob', 'dateOfBirth', '1995-06-15']] },
  { id: 'job', issuer: 'Acme Corp', claims: [['j-email', 'email', 'john@acme.com'], ['j-dob', 'dateOfBirth', '1995-06-16']] },
]);
const emailConflict: Conflict = {
  conflictId: 'c-email',
  attribute: 'email',
  claimAId: 'u-email',
  claimAValue: 'john@uni.edu',
  claimBId: 'j-email',
  claimBValue: 'john@acme.com',
};
const dobConflict: Conflict = {
  conflictId: 'c-dob',
  attribute: 'dateOfBirth',
  claimAId: 'u-dob',
  claimAValue: '1995-06-15',
  claimBId: 'j-dob',
  claimBValue: '1995-06-16',
};

describe('ConflictsView', () => {
  it('keeps the chosen value', async () => {
    const api = mockApi({ 'graphql:resolveConflict': () => json(200, { data: { resolveConflict: true } }) }, graph, [emailConflict]);
    renderInDashboard(<ConflictsView />);

    await userEvent.click(await screen.findByRole('button', { name: 'Keep john@uni.edu' }));

    expect(await screen.findByText('Email settled as john@uni.edu')).toBeTruthy();
    expect(sent(api, '/graphql').filter((b) => b.query.includes('resolveConflict')).map((b) => b.variables)).toEqual([
      { conflictId: 'c-email', preferredClaimId: 'u-email' },
    ]);
  });

  it('says so when another tab settled it first', async () => {
    mockApi(
      {
        'graphql:resolveConflict': () =>
          json(200, { errors: [{ message: 'already resolved', extensions: { code: 'ALREADY_RESOLVED' } }] }),
      },
      graph,
      [emailConflict],
    );
    renderInDashboard(<ConflictsView />);

    await userEvent.click(await screen.findByRole('button', { name: 'Keep john@acme.com' }));
    expect(await screen.findByText('Email was already settled elsewhere')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps the conflict open when saving fails', async () => {
    mockApi(
      { 'graphql:resolveConflict': () => json(200, { errors: [{ message: 'could not save your choice' }] }) },
      graph,
      [emailConflict],
    );
    renderInDashboard(<ConflictsView />);

    await userEvent.click(await screen.findByRole('button', { name: 'Keep john@acme.com' }));
    expect((await screen.findByRole('alert')).textContent).toBe(
      'Not everything was saved: could not save your choice. The list below shows what did.',
    );
  });

  it('saves the choices it can and reports the one it could not', async () => {
    // One fact disputed between the same two values twice: the first saves, the second fails.
    let calls = 0;
    const api = mockApi(
      {
        'graphql:resolveConflict': () => {
          calls += 1;
          return calls === 1
            ? json(200, { data: { resolveConflict: true } })
            : json(200, { errors: [{ message: 'could not save your choice' }] });
        },
      },
      graph,
      [emailConflict, { ...emailConflict, conflictId: 'c-email-2', attribute: 'email' }],
    );
    renderInDashboard(<ConflictsView />);

    await userEvent.click(await screen.findByRole('button', { name: 'Keep john@uni.edu' }));

    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(sent(api, '/graphql').filter((body) => body.query.includes('resolveConflict'))).toHaveLength(2);
  });

  it('hides private values until one is revealed', async () => {
    mockApi({}, graph, [dobConflict]);
    renderInDashboard(<ConflictsView />);

    expect(await screen.findAllByRole('button', { name: 'Keep this value' })).toHaveLength(2);
    expect(screen.queryByText('15 Jun 1995')).toBeNull();

    await userEvent.click(screen.getAllByRole('button', { name: 'Show date of birth' })[0]);
    expect(screen.getByText('15 Jun 1995')).toBeTruthy();
    expect(screen.queryByText('16 Jun 1995')).toBeNull();
  });

  it('shows nothing to settle when there are no conflicts', async () => {
    mockApi({}, graph, []);
    renderInDashboard(<ConflictsView />);
    expect(await screen.findByText('No open conflicts')).toBeTruthy();
  });
});
