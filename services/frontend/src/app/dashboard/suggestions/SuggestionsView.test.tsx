import { fireEvent, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { graphOf, json, mockApi, renderInDashboard, sent } from '@/test/utils';
import type { LinkSuggestion } from '@/types/graph';
import { SuggestionsView } from './SuggestionsView';

const graph = graphOf([
  {
    id: 'job',
    type: 'EmploymentCredential',
    issuer: 'Acme Corp',
    claims: [
      ['j-name', 'name', 'John Doe'],
      ['j-email', 'email', 'john@acme.com'],
    ],
  },
  {
    id: 'uni',
    type: 'UniversityDegreeCredential',
    issuer: 'Example University',
    claims: [
      ['u-name', 'name', 'John Doe'],
      ['u-email', 'email', 'john@uni.edu'],
    ],
  },
]);

const suggestion: LinkSuggestion = {
  pairId: 'job|uni',
  sourceId: 'job',
  targetId: 'uni',
  score: 0.93,
  contributions: [
    { feature: 'name_similarity', value: 1, weight: 0.5 },
    { feature: 'email_match', value: 0, weight: -0.1 },
  ],
};

const suggestionsRoute = (suggestions: LinkSuggestion[]) => () =>
  json(200, { data: { linkSuggestions: suggestions } });

describe('SuggestionsView', () => {
  it('shows each pair with the reason it scored high', async () => {
    mockApi({ 'graphql:linkSuggestions': suggestionsRoute([suggestion]) }, graph);
    renderInDashboard(<SuggestionsView />);

    expect(await screen.findByText('93%')).toBeTruthy();
    expect(screen.getByText('Strong match')).toBeTruthy();
    expect(screen.getByText('Exactly the same name')).toBeTruthy();
    expect(screen.getByText(/Counts against: different email addresses/)).toBeTruthy();
    expect(screen.getByText('1 pair of your credentials may describe the same person')).toBeTruthy();
  });

  it('confirms a pair and takes it off the list', async () => {
    const api = mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:confirmLink': () => json(200, { data: { confirmLink: true } }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    await userEvent.click(await screen.findByRole('button', { name: /^Same person/ }));

    expect(
      await screen.findByText(
        'Marked as the same person: Employment from Acme Corp and University degree from Example University',
      ),
    ).toBeTruthy();
    expect(sent(api, '/graphql').filter((body) => body.query.includes('confirmLink')).map((body) => body.variables)).toEqual([
      { sourceId: 'job', targetId: 'uni' },
    ]);
    expect(screen.queryByText('Same person?')).toBeNull();
  });

  it('sends one answer when the same button is clicked twice', async () => {
    const api = mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:confirmLink': () => json(200, { data: { confirmLink: true } }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    const button = await screen.findByRole('button', { name: /^Same person/ });
    fireEvent.click(button);
    fireEvent.click(button);

    expect(await screen.findByText(/^Marked as the same person/)).toBeTruthy();
    expect(sent(api, '/graphql').filter((body) => body.query.includes('confirmLink'))).toHaveLength(1);
  });

  it('rejects a pair with the reject mutation', async () => {
    const api = mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:rejectLink': () => json(200, { data: { rejectLink: true } }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    await userEvent.click(await screen.findByRole('button', { name: /^Not the same/ }));

    expect(await screen.findByText(/^Not the same person: Employment from Acme Corp/)).toBeTruthy();
    expect(sent(api, '/graphql').filter((body) => body.query.includes('rejectLink')).map((body) => body.variables)).toEqual([
      { sourceId: 'job', targetId: 'uni' },
    ]);
  });

  it('says a pair was already answered in another tab, and still drops it', async () => {
    mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:confirmLink': () =>
          json(200, { errors: [{ message: 'link already decided', extensions: { code: 'ALREADY_DECIDED' } }] }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    await userEvent.click(await screen.findByRole('button', { name: /^Same person/ }));

    expect(await screen.findByText('That pair was already answered, here or in another tab')).toBeTruthy();
    expect(screen.queryByText('Same person?')).toBeNull();
  });

  it('reports a pair that has left the graph without saving anything', async () => {
    mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:confirmLink': () => json(200, { data: { confirmLink: false } }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    await userEvent.click(await screen.findByRole('button', { name: /^Same person/ }));

    expect(await screen.findByText('That pair is no longer in your graph, so nothing was saved')).toBeTruthy();
  });

  it('keeps the pair on screen when the answer could not be saved', async () => {
    mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion]),
        'graphql:confirmLink': () =>
          json(200, { errors: [{ message: 'could not save your answer, please try again' }] }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    await userEvent.click(await screen.findByRole('button', { name: /^Same person/ }));

    expect(await screen.findByRole('alert')).toHaveProperty(
      'textContent',
      'Your answer was not saved: could not save your answer, please try again',
    );
    expect(screen.getByText('Same person?')).toBeTruthy();
  });

  it('answers the selected pair from the keyboard', async () => {
    const second: LinkSuggestion = { ...suggestion, pairId: 'job|gov', targetId: 'gov', score: 0.81 };
    const api = mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([suggestion, second]),
        'graphql:rejectLink': () => json(200, { data: { rejectLink: true } }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    // The first pair is selected on arrival, so J moves to the second before N answers it.
    await screen.findAllByText('Same person?');
    fireEvent.keyDown(window, { key: 'j' });
    fireEvent.keyDown(window, { key: 'n' });

    await screen.findByText(/^Not the same person: /);
    expect(sent(api, '/graphql').filter((body) => body.query.includes('rejectLink')).map((b) => b.variables)).toEqual([
      { sourceId: 'job', targetId: 'gov' },
    ]);
  });

  it('leaves shortcuts alone when a modifier is held', async () => {
    const api = mockApi({ 'graphql:linkSuggestions': suggestionsRoute([suggestion]) }, graph);
    renderInDashboard(<SuggestionsView />);

    await screen.findByText('Same person?');
    fireEvent.keyDown(window, { key: 'y', metaKey: true });
    fireEvent.keyDown(window, { key: 'n', ctrlKey: true });

    expect(sent(api, '/graphql').filter((body) => body.query.includes('confirmLink'))).toHaveLength(0);
    expect(sent(api, '/graphql').filter((body) => body.query.includes('rejectLink'))).toHaveLength(0);
  });

  // An empty list is what the user sees after answering everything, when the graph is
  // too thin to pair, and when the sleeping scorer has nothing cached. The page cannot
  // tell those apart, so the title must be true of all three and the body explains what
  // makes a pair appear instead of guessing why there is none.
  it('offers a check and a way to add evidence, without claiming which case it is', async () => {
    const api = mockApi({ 'graphql:linkSuggestions': suggestionsRoute([]) }, graph);
    renderInDashboard(<SuggestionsView />);

    expect(await screen.findByText('Nothing to review right now')).toBeTruthy();
    expect(screen.getByText(/thin matches are held back/)).toBeTruthy();
    expect(screen.getByText(/can mean it is waking up/)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Add a credential' })).toBeTruthy();

    await userEvent.click(screen.getByRole('button', { name: 'Check again' }));

    expect(sent(api, '/graphql').filter((body) => body.query.includes('linkSuggestions')).length).toBeGreaterThan(1);
  });

  // The graph request is the only source of the credential count, and it is empty while
  // loading and after a failure. Saying "you have no credentials" then would be a lie
  // about the user's account, and after a failure it would stay on screen for good.
  it('does not claim the user has no credentials when the graph failed to load', async () => {
    mockApi(
      {
        'graphql:linkSuggestions': suggestionsRoute([]),
        'graphql:identityGraph': () => json(500, { error: 'graph unavailable' }),
      },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    expect(await screen.findByText('Nothing to review right now')).toBeTruthy();
    expect(screen.getByText(/thin matches are held back/)).toBeTruthy();
    expect(screen.queryByText(/You have no credentials/)).toBeNull();
  });

  it('asks for a second credential when there is only one, rather than staying blank', async () => {
    const oneCredential = graphOf([
      { id: 'job', type: 'EmploymentCredential', issuer: 'Acme Corp', claims: [['j-name', 'name', 'John Doe']] },
    ]);
    mockApi({ 'graphql:linkSuggestions': suggestionsRoute([]) }, oneCredential);
    renderInDashboard(<SuggestionsView />);

    expect(await screen.findByText('Nothing to review right now')).toBeTruthy();
    expect(screen.getByText(/You have one credential and a pair needs two/)).toBeTruthy();
    expect(screen.queryByText(/thin matches are held back/)).toBeNull();
  });

  it('shows an error with a retry when scoring fails', async () => {
    mockApi(
      { 'graphql:linkSuggestions': () => json(200, { errors: [{ message: 'the scorer is unavailable' }] }) },
      graph,
    );
    renderInDashboard(<SuggestionsView />);

    expect(await screen.findByText('Suggestions could not be loaded')).toBeTruthy();
    expect(screen.getByText('the scorer is unavailable')).toBeTruthy();
  });
});
