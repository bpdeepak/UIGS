import type { ApiError } from './http';

/** What the assistant answered, as the dashboard shows it. */
export interface AssistantReply {
  answer: string;
  /** groq, gemini, or none when no model is configured. */
  provider: string;
  proposals: { kind: string; conflictId?: string; preferredClaimId?: string; note?: string }[];
}

/** The questions worth offering, since a blank box asks the visitor to guess. */
export const EXAMPLE_QUESTIONS = [
  'Which of my credentials might describe the same person?',
  'What do my credentials disagree about?',
  'Which of my credentials is out of date?',
];

export const MAX_QUESTION_LENGTH = 500;

/**
 * How long one question waits before the dashboard gives up.
 *
 * A free-tier service can take most of a minute to wake, so this is generous; it
 * exists so a request that will never answer frees the button instead of leaving
 * it spinning with no answer and no error.
 */
export const ASK_TIMEOUT_MS = 75_000;

/**
 * The assistant's failures in words a visitor can act on.
 *
 * Each code means something different: one is a deployment gap, one is a spent
 * budget, one is temporary. Saying "something went wrong" for all three would
 * hide the only one the visitor can do something about.
 */
export function assistantError(error: unknown): { message: string; temporary: boolean } {
  const code = (error as ApiError | undefined)?.code;
  switch (code) {
    case 'ASSISTANT_DISABLED':
      return { message: 'The assistant is not configured on this deployment. Everything else on this page works.', temporary: false };
    case 'ASSISTANT_DEMO_RESTING':
      return { message: 'The demo has answered as many questions as it can today, so the assistant is resting until midnight UTC. Nothing else on this page is affected.', temporary: false };
    case 'ASSISTANT_QUOTA':
      return { message: 'Today’s question budget is spent. It resets tomorrow.', temporary: false };
    case 'ASSISTANT_UNPARSEABLE':
      return { message: 'The assistant could not produce a usable answer. Asking again, or asking something narrower, usually works.', temporary: true };
    case 'ASSISTANT_UNAVAILABLE':
      return { message: 'The assistant\u2019s model refused the request, which is a key or model problem on the server. Everything else on this page works.', temporary: false };
    case 'ASSISTANT_BUSY':
      return { message: 'The assistant is busy right now. Try again in a minute.', temporary: true };
    case 'ASSISTANT_TIMEOUT':
      return { message: 'The assistant did not answer in time. It is usually a sleeping server; ask again and it will be awake.', temporary: true };
    case 'BAD_USER_INPUT':
      return { message: 'Ask a question of up to 500 characters.', temporary: false };
    default:
      return { message: error instanceof Error ? error.message : 'The assistant could not answer.', temporary: true };
  }
}

/** The provider as a sentence, so "groq" is not mistaken for a person. */
export function providerLabel(provider: string): string {
  if (provider === 'groq') return 'Answered by Groq';
  if (provider === 'gemini') return 'Answered by Gemini';
  return 'Answered without a model';
}
