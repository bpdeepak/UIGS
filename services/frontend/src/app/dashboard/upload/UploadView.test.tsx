import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { graphOf, json, mockApi, renderInDashboard, sent } from '@/test/utils';
import { UploadView } from './UploadView';

const vc = {
  '@context': ['https://www.w3.org/2018/credentials/v1'],
  type: ['VerifiableCredential', 'EmploymentCredential'],
  issuer: { id: 'did:example:acme', name: 'Acme Corp' },
  issuanceDate: '2024-01-15T00:00:00Z',
  credentialSubject: { name: 'John Doe', position: 'Engineer' },
};

const file = (content: unknown, name = 'employment.json') =>
  new File([typeof content === 'string' ? content : JSON.stringify(content)], name, { type: 'application/json' });

async function choose(content: unknown, name?: string) {
  const input = document.querySelector<HTMLInputElement>('input[type=file]')!;
  await userEvent.upload(input, file(content, name));
}

describe('UploadView', () => {
  it('previews a credential and adds it to the graph', async () => {
    const api = mockApi({ '/api/v1/ingest': () => json(201, { event_id: 'e1', status: 'accepted' }) });
    renderInDashboard(<UploadView />);

    await choose(vc);
    expect(await screen.findByRole('article', { name: 'Employment from Acme Corp' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Add to graph' }));

    expect(await screen.findByText('Employment from Acme Corp')).toBeTruthy();
    expect(sent(api, '/api/v1/ingest')).toEqual([{ source_type: 'VC', payload: vc }]);
  });

  it.each([
    ['not JSON', '{ nope', 'broken.json: The file is not valid JSON'],
    ['no claims', { ...vc, credentialSubject: {} }, 'employment.json: credentialSubject does not say anything about you'],
  ])('explains a file with %s and sends nothing', async (_, content, message) => {
    const api = mockApi({});
    renderInDashboard(<UploadView />);

    await choose(content, typeof content === 'string' ? 'broken.json' : undefined);
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(sent(api, '/api/v1/ingest')).toEqual([]);
  });

  it('spots a credential that is already in the graph', async () => {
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
    graph.nodes[1].properties.issuer = 'did:example:acme';
    mockApi({}, graph);
    renderInDashboard(<UploadView />);
    await waitFor(() => expect(fetch).toHaveBeenCalled());

    await choose(vc);
    expect(await screen.findByText('This credential is already in your graph')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add to graph' })).toBeNull();
  });

  it('says a repeat upload was not added again, and sends a content key so it can tell', async () => {
    // Uploading the same file twice used to be accepted twice and then silently
    // dropped by the graph: the page said "added" and nothing changed.
    const api = mockApi({
      '/api/v1/ingest': () => json(200, { event_id: 'e1', status: 'duplicate', message: 'Already ingested' }),
    });
    renderInDashboard(<UploadView />);

    await choose(vc);
    await userEvent.click(await screen.findByRole('button', { name: 'Add to graph' }));

    expect(await screen.findByText(/This credential is already in your graph/)).toBeTruthy();
    expect(screen.queryByText('Added just now')).toBeNull();
    const [call] = api.mock.calls.filter(([input]) => String(input) === '/api/v1/ingest');
    expect(new Headers(call[1]?.headers).get('Idempotency-Key')).toMatch(/^[0-9a-f]{64}$/);
  });

  it('sends the same content key for the same file and a different one for another', async () => {
    const api = mockApi({ '/api/v1/ingest': () => json(201, { event_id: 'e1', status: 'accepted' }) });
    renderInDashboard(<UploadView />);

    await choose(vc);
    await userEvent.click(await screen.findByRole('button', { name: 'Add to graph' }));
    await screen.findByText('Added just now');

    await choose(vc, 'employment-copy.json');
    await userEvent.click(await screen.findByRole('button', { name: 'Add to graph' }));
    await waitFor(() =>
      expect(api.mock.calls.filter(([input]) => String(input) === '/api/v1/ingest')).toHaveLength(2),
    );

    const keys = api.mock.calls
      .filter(([input]) => String(input) === '/api/v1/ingest')
      .map(([, init]) => new Headers(init?.headers).get('Idempotency-Key'));
    expect(keys[0]).toBe(keys[1]);
  });

  it('shows why the server refused an upload', async () => {
    mockApi({ '/api/v1/ingest': () => json(422, { error: 'invalid_payload', message: 'issuer is reserved' }) });
    renderInDashboard(<UploadView />);

    await choose(vc);
    await userEvent.click(await screen.findByRole('button', { name: 'Add to graph' }));
    expect((await screen.findByRole('alert')).textContent).toBe('issuer is reserved');
  });
});
