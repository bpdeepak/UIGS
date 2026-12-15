'use client';

import { useState } from 'react';
import Link from 'next/link';
import { ArrowRight, Send, Sparkles } from 'lucide-react';
import clsx from 'clsx';
import { buttonClass } from '@/components/ui/button';
import { WakingNotice } from '@/components/session/WakingNotice';
import { useAssistant } from '@/hooks/useAssistant';
import { assistantError, EXAMPLE_QUESTIONS, MAX_QUESTION_LENGTH, providerLabel } from '@/lib/assistant';

/**
 * Asks the identity assistant about the caller's own graph. The answer is text;
 * anything it wants to change comes back as a proposal the visitor has to open,
 * because the assistant never writes to the graph itself.
 */
export function AssistantPanel({ className }: { className?: string }) {
  const { askQuestion, ask, asked, reply } = useAssistant();
  const [question, setQuestion] = useState('');
  const failure = ask.error ? assistantError(ask.error) : null;
  const configured = failure?.message.startsWith('The assistant is not configured') !== true;

  const submit = (text: string) => {
    const trimmed = text.trim();
    if (trimmed.length === 0 || ask.isPending) return;
    askQuestion(trimmed);
    // The question is shown with the answer, so the box is free for the next one and
    // the examples come back.
    setQuestion('');
  };

  return (
    <section aria-labelledby="assistant" className={clsx('rounded-xl bg-surface p-5 ring-1 ring-line', className)}>
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 id="assistant" className="text-lg leading-6 font-medium">
            Ask your graph
          </h2>
          <p className="mt-1 text-sm leading-5 text-ink-2">Reads your credentials, never changes them</p>
        </div>
        <Sparkles aria-hidden size={18} strokeWidth={1.5} className="mt-1 shrink-0 text-ink-3" />
      </div>

      <form
        className="mt-4 flex flex-col gap-2 sm:flex-row"
        onSubmit={(event) => {
          event.preventDefault();
          submit(question);
        }}
      >
        <label htmlFor="assistant-question" className="sr-only">
          Your question about your identity graph
        </label>
        <input
          id="assistant-question"
          value={question}
          maxLength={MAX_QUESTION_LENGTH}
          disabled={!configured || ask.isPending}
          onChange={(event) => setQuestion(event.target.value)}
          placeholder="What do my credentials disagree about?"
          className="h-11 min-w-0 flex-1 rounded-lg border border-line-strong bg-surface px-3 text-base text-ink transition-colors duration-150 hover:border-ink-3 disabled:opacity-60"
        />
        <button
          type="submit"
          disabled={!configured || ask.isPending || question.trim() === ''}
          className={buttonClass('primary')}
        >
          <Send aria-hidden size={16} strokeWidth={1.5} />
          Ask
        </button>
      </form>

      {!ask.isPending && !failure && question.trim() === '' && (
        <ul className="mt-3 flex flex-wrap gap-2">
          {EXAMPLE_QUESTIONS.map((example) => (
            <li key={example}>
              <button
                type="button"
                onClick={() => {
                  setQuestion(example);
                  submit(example);
                }}
                className="rounded-lg bg-raised px-2.5 py-1 text-xs leading-5 text-ink-2 transition-colors duration-150 hover:bg-line-strong hover:text-ink"
              >
                {example}
              </button>
            </li>
          ))}
        </ul>
      )}

      <div aria-live="polite" className="mt-4">
        {ask.isPending && (
          <div className="space-y-2">
            <p className="text-sm leading-5 text-ink-2">Reading your graph...</p>
            <WakingNotice afterMs={5000} />
            <div aria-hidden className="space-y-2">
              <div className="h-3 w-11/12 animate-pulse rounded-full bg-raised" />
              <div className="h-3 w-9/12 animate-pulse rounded-full bg-raised" />
              <div className="h-3 w-10/12 animate-pulse rounded-full bg-raised" />
            </div>
          </div>
        )}

        {failure && (
          <p role="alert" className="rounded-lg bg-stamp-wash px-3 py-2 text-sm leading-5 text-stamp">
            {failure.message}
          </p>
        )}

        {reply && !ask.isPending && (
          <div className="enter">
            {asked && <p className="text-xs leading-4 text-ink-3">You asked: {asked}</p>}
            <p className="mt-1 text-sm leading-6 whitespace-pre-line text-ink">{reply.answer}</p>
            <p className="mt-2 text-xs leading-4 text-ink-3">{providerLabel(reply.provider)}</p>

            {reply.proposals.length > 0 && (
              <div className="mt-3 border-t border-line pt-3">
                <p className="text-xs leading-4 text-ink-3">Suggested changes, none applied</p>
                <ul className="mt-2 space-y-2">
                  {reply.proposals.map((proposal, index) => (
                    <li
                      key={`${proposal.kind}-${index}`}
                      className="rounded-lg bg-raised px-3 py-2 text-sm leading-5"
                    >
                      {proposal.note ?? proposal.kind}
                      {proposal.conflictId && (
                        <Link
                          href="/dashboard/conflicts"
                          className="ml-2 inline-flex items-center gap-1 rounded-sm text-sm font-medium text-accent-ink hover:underline"
                        >
                          Review
                          <ArrowRight aria-hidden size={14} strokeWidth={1.5} />
                        </Link>
                      )}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
