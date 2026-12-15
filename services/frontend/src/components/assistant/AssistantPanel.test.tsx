import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { json, mockApi, renderInDashboard, sent } from '@/test/utils';
import { AssistantPanel } from './AssistantPanel';

// The wait is 75 seconds in the app; the test cannot sit through that, so it is
// shortened here and nothing else about the module changes.
vi.mock('@/lib/assistant', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/assistant')>()),
  ASK_TIMEOUT_MS: 50,
}));

const answered = (provider = 'groq') => () =>
  json(200, {
    data: {
      askAssistant: {
        answer: 'Two credentials share a name and a date of birth: Government ID and University degree.',
        provider,
        proposals: [],
      },
    },
  });

describe('AssistantPanel', () => {
  it('asks the question and shows the answer with its provider', async () => {
    const api = mockApi({ 'graphql:askAssistant': answered() });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'What disagrees?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));

    expect(await screen.findByText(/Government ID and University degree/)).toBeTruthy();
    expect(screen.getByText('Answered by Groq')).toBeTruthy();
    expect(sent(api, '/graphql').filter((body) => body.query.includes('askAssistant')).map((b) => b.variables)).toEqual([
      { question: 'What disagrees?' },
    ]);
  });

  it('asks an example question in one click', async () => {
    mockApi({ 'graphql:askAssistant': answered('gemini') });
    renderInDashboard(<AssistantPanel />);

    await userEvent.click(await screen.findByRole('button', { name: 'Which of my credentials is out of date?' }));

    expect(await screen.findByText('Answered by Gemini')).toBeTruthy();
  });

  it('shows proposed changes as something to open, not something applied', async () => {
    mockApi({
      'graphql:askAssistant': () =>
        json(200, {
          data: {
            askAssistant: {
              answer: 'Your date of birth differs.',
              provider: 'groq',
              proposals: [{ kind: 'resolve_conflict', conflictId: 'c-dob', preferredClaimId: 'g-dob', note: 'Keep the government value' }],
            },
          },
        }),
    });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'What disagrees?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));

    expect(await screen.findByText('Keep the government value')).toBeTruthy();
    expect(screen.getByText('Suggested changes, none applied')).toBeTruthy();
    expect(screen.getByRole('link', { name: /Review/ })).toBeTruthy();
  });

  it('says plainly when the deployment has no assistant, and stops asking', async () => {
    mockApi({
      'graphql:askAssistant': () =>
        json(200, { errors: [{ message: 'assistant is not configured', extensions: { code: 'ASSISTANT_DISABLED' } }] }),
    });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'Anything?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));

    expect(await screen.findByRole('alert')).toHaveProperty(
      'textContent',
      'The assistant is not configured on this deployment. Everything else on this page works.',
    );
    expect(screen.getByLabelText(/your question/i)).toHaveProperty('disabled', true);
  });

  it('says the budget is spent rather than calling it a failure', async () => {
    mockApi({
      'graphql:askAssistant': () =>
        json(200, { errors: [{ message: 'quota', extensions: { code: 'ASSISTANT_QUOTA' } }] }),
    });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'Anything?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));

    expect((await screen.findByRole('alert')).textContent).toContain('question budget is spent');
  });

  it('keeps asking available when the assistant is only busy', async () => {
    mockApi({
      'graphql:askAssistant': () =>
        json(200, { errors: [{ message: 'busy', extensions: { code: 'ASSISTANT_BUSY' } }] }),
    });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'Anything?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));

    expect((await screen.findByRole('alert')).textContent).toContain('busy right now');
    expect(screen.getByLabelText(/your question/i)).toHaveProperty('disabled', false);
  });
  it('brings the example questions back once the box is empty again', async () => {
    mockApi({ 'graphql:askAssistant': answered() });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'What disagrees?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));
    await screen.findByText(/Government ID and University degree/);

    // The answer used to hide the examples for good: they were keyed off "no reply".
    expect(await screen.findByRole('button', { name: 'Which of my credentials is out of date?' })).toBeTruthy();
  });

  it('sends the privacy switch with the question, so the answer matches the cards', async () => {
    const api = mockApi({ 'graphql:askAssistant': answered() });
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'When was I born?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));
    await screen.findByText(/Government ID and University degree/);

    const [call] = api.mock.calls.filter(([input]) => String(input) === '/graphql');
    // Private details are hidden by default, so the switch is simply absent.
    expect(new Headers(call[1]?.headers).get('X-Reveal-Private')).toBeNull();
  });

  it('gives up on a question that never answers instead of leaving the button stuck', async () => {
    // The retest saw the Ask button disabled for 90+ seconds with no answer and no
    // error. A request that never settles has to be abandoned and reported.
    vi.stubGlobal(
      'fetch',
      vi.fn(
        (_input: RequestInfo | URL, init?: RequestInit) =>
          new Promise<Response>((_resolve, reject) => {
            init?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
          }),
      ),
    );
    renderInDashboard(<AssistantPanel />);

    await userEvent.type(screen.getByLabelText(/your question/i), 'Anything?');
    await userEvent.click(screen.getByRole('button', { name: /ask/i }));
    expect(screen.getByRole('button', { name: /ask/i })).toHaveProperty('disabled', true);

    expect((await screen.findByRole('alert', {}, { timeout: 3000 })).textContent).toContain('did not answer in time');
    // The box takes a question again, so the visitor is not stuck waiting on a
    // request that will never answer.
    expect(screen.getByLabelText(/your question/i)).toHaveProperty('disabled', false);
  });
});

