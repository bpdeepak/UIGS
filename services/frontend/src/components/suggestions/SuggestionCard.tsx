'use client';

import { Check, X } from 'lucide-react';
import clsx from 'clsx';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { PrivateValue } from '@/components/privacy/Privacy';
import { buttonClass } from '@/components/ui/button';
import { attributeLabel, type IdentityDocument } from '@/lib/identity';
import { pairLabel, reasons, scoreLabel, scorePercent, sharedClaims } from '@/lib/links';
import type { LinkSuggestion } from '@/types/graph';

interface SuggestionCardProps {
  suggestion: LinkSuggestion;
  left?: IdentityDocument;
  right?: IdentityDocument;
  onDecide: (confirmed: boolean) => void;
  /** This pair's answer is being saved. */
  busy?: boolean;
  /** The pair the keyboard is on. */
  focused?: boolean;
  /** Why this pair's answer failed, if it did. */
  error?: string;
}

/**
 * One suggested pair: the two credentials, the facts they agree on, the scorer's
 * reasons with the weight of each, and the two answers that settle it.
 */
export function SuggestionCard({ suggestion, left, right, onDecide, busy, focused, error }: SuggestionCardProps) {
  const { supports, against } = reasons(suggestion);
  const shared = sharedClaims(left, right);
  const pair = pairLabel(left, right);

  return (
    <article
      aria-current={focused ? 'true' : undefined}
      className={clsx(
        'enter rounded-xl bg-surface p-5 ring-1 ring-line transition-shadow duration-150 md:p-6',
        focused && 'ring-2 ring-accent/60',
      )}
    >
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <p className="font-mono text-xs leading-4 text-ink-3">Suggested pair</p>
          <h2 className="mt-1 text-lg leading-6 font-medium">Same person?</h2>
        </div>
        <div className="text-right">
          <p className="font-mono text-[28px] leading-8 tabular-nums">{scorePercent(suggestion.score)}%</p>
          <p className="text-xs leading-4 text-ink-3">{scoreLabel(suggestion.score)}</p>
        </div>
      </div>

      <div
        aria-hidden
        className="mt-4 h-1.5 w-full overflow-hidden rounded-full bg-raised"
        title={`Score ${suggestion.score.toFixed(3)}`}
      >
        <div className="h-full rounded-full bg-accent" style={{ width: `${scorePercent(suggestion.score)}%` }} />
      </div>

      <div className="mt-5 grid items-start gap-4 sm:grid-cols-2">
        <SuggestionSide document={left} />
        <SuggestionSide document={right} />
      </div>

      {shared.length > 0 && (
        <div className="mt-5">
          <h3 className="text-sm leading-5 font-medium">What both say</h3>
          <ul className="mt-2 flex flex-wrap gap-2">
            {shared.map((claim) => (
              <li
                key={`${claim.attribute}:${claim.value}`}
                className="max-w-full rounded-lg bg-raised px-2.5 py-1 text-xs leading-5"
              >
                <span className="text-ink-3">{attributeLabel(claim.attribute)}: </span>
                <span className="font-medium break-words">
                  <PrivateValue attribute={claim.attribute} value={claim.value} />
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}

      <div className="mt-5">
        <h3 className="text-sm leading-5 font-medium">Why the scorer thinks so</h3>
        <ul className="mt-2 max-w-xl space-y-1.5">
          {supports.map((reason) => (
            <li key={reason.feature} className="grid grid-cols-[minmax(0,1fr)_5rem_2rem] items-center gap-3 text-sm leading-5">
              <span className="min-w-0 text-ink-2" title={reason.sentence}>
                {reason.sentence}
              </span>
              <span aria-hidden className="h-1.5 overflow-hidden rounded-full bg-raised">
                <span className="block h-full rounded-full bg-accent" style={{ width: `${Math.round(reason.share * 100)}%` }} />
              </span>
              <span className="text-right font-mono text-xs text-ink-3 tabular-nums">{Math.round(reason.weight * 100)}</span>
            </li>
          ))}
        </ul>
        {against.length > 0 && (
          <p className="mt-2 text-xs leading-4 text-ink-3">
            Counts against: {against.map((reason) => reason.sentence.toLowerCase()).join('; ')}
          </p>
        )}
      </div>

      <div className="mt-6 flex flex-wrap items-center gap-2 border-t border-line pt-4">
        <button onClick={() => onDecide(true)} disabled={busy} className={buttonClass('primary')}>
          <Check aria-hidden size={18} strokeWidth={1.5} />
          Same person
          <span className="sr-only">: {pair}</span>
        </button>
        <button onClick={() => onDecide(false)} disabled={busy} className={buttonClass('secondary')}>
          <X aria-hidden size={18} strokeWidth={1.5} />
          Not the same
          <span className="sr-only">: {pair}</span>
        </button>
        {busy && (
          <span role="status" className="text-sm leading-5 text-ink-3">
            Saving your answer
          </span>
        )}
      </div>

      {error && (
        <p role="alert" className="mt-3 rounded-lg bg-stamp-wash px-3 py-2 text-sm leading-5 text-stamp">
          Your answer was not saved: {error}
        </p>
      )}
    </article>
  );
}

/** A credential in the pair, or a note when it has left the graph since scoring. */
function SuggestionSide({ document }: { document?: IdentityDocument }) {
  if (!document) {
    return (
      <p className="rounded-xl bg-raised px-5 py-4 text-sm leading-5 text-ink-2 ring-1 ring-line">
        This credential is no longer in your graph. Refresh to score the remaining pairs.
      </p>
    );
  }
  return <CredentialDocument document={document} maxClaims={3} />;
}
