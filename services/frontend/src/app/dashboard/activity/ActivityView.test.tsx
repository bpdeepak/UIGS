import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { graphOf, json, mockApi, renderInDashboard } from '@/test/utils';
import type { AuditEvent } from '@/lib/api-client';
import { ActivityView, describe as describeEvent } from './ActivityView';

const graph = graphOf([
  { id: 'gov', issuer: 'Gov', claims: [['dob', 'dateOfBirth', '1995-06-15']] },
  { id: 'uni', issuer: 'Example University', claims: [['email', 'email', 'john@uni.edu']] },
]);
const documents = [
  { id: 'gov', type: 'ID', issuer: 'Gov', issuerId: 'gov', expired: false, ink: '', claims: [{ id: 'dob', attribute: 'dateOfBirth', value: '1995-06-15' }] },
];
const event = (source_type: AuditEvent['source_type'], raw_payload: unknown, created_at = '2026-12-12T10:30:00Z'): AuditEvent => ({
  event_id: `${source_type}-${created_at}`,
  source_type,
  raw_payload,
  created_at,
});

describe('describe', () => {
  it.each([
    [event('VC', { '@context': ['x'], type: ['VerifiableCredential', 'UniversityDegreeCredential'], issuer: { id: 'did:u', name: 'Example University' }, issuanceDate: '2024-01-15', credentialSubject: { name: 'J' } }),
      { title: 'Added university degree', detail: 'From Example University' }],
    [event('VC', { broken: true }), { title: 'Added a credential' }],
    [event('OIDC', { email: 'j@gmail.com' }), { title: 'Signed in with Google', detail: 'j@gmail.com' }],
    [event('RESET', { credentials: [{}, {}] }), { title: 'Demo reset', detail: 'Replaced with 2 sample credentials' }],
    [event('DECISION', { preferred_claim_id: 'gone' }), { title: 'Settled a conflict', detail: 'Those credentials are no longer in your graph' }],
  ])('describes %#', (e, expected) => {
    expect(describeEvent(e, documents, false)).toEqual(expected);
  });

  it('masks a private value that was kept', () => {
    const settled = event('DECISION', { preferred_claim_id: 'dob' });
    expect(describeEvent(settled, documents, false).detail).toBe('Kept •••••• from Gov');
    expect(describeEvent(settled, documents, true).detail).toBe('Kept 15 Jun 1995 from Gov');
  });
});

describe('ActivityView', () => {
  it('lists entries by day, newest first', async () => {
    mockApi(
      {
        '/api/v1/events': () =>
          json(200, {
            events: [
              event('DECISION', { preferred_claim_id: 'email' }, '2026-12-12T10:30:00Z'),
              event('RESET', { credentials: [{}] }, '2026-12-11T09:00:00Z'),
            ],
          }),
      },
      graph,
    );
    renderInDashboard(<ActivityView />);

    const days = await screen.findAllByRole('region');
    expect(days.map((d) => d.getAttribute('aria-label'))).toEqual(['Saturday, 12 December 2026', 'Friday, 11 December 2026']);
    expect(await screen.findByText('Kept john@uni.edu from Example University')).toBeTruthy();
  });

  it('says when there is nothing yet', async () => {
    mockApi({ '/api/v1/events': () => json(200, { events: [] }) });
    renderInDashboard(<ActivityView />);
    expect(await screen.findByText('Nothing has happened yet')).toBeTruthy();
  });
});
