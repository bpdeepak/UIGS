'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';
import { Header } from '@/components/layout/Header';
import { SuggestionCard } from '@/components/suggestions/SuggestionCard';
import { EmptyState, ErrorState } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';
import { WakingNotice } from '@/components/session/WakingNotice';
import { useGraph } from '@/hooks/useGraph';
import { useLinkSuggestions } from '@/hooks/useLinkSuggestions';
import { pairLabel } from '@/lib/links';
import type { LinkSuggestion } from '@/types/graph';

export function SuggestionsView() {
  const { documents, isLoading: graphLoading, error: graphError } = useGraph();
  const { suggestions, isLoading, isFetching, error, refetch, answer: answerPair, decidingPairId, failedPairId, decideError } =
    useLinkSuggestions();
  const [notice, setNotice] = useState<string | null>(null);
  const [focused, setFocused] = useState(0);

  const activeIndex = suggestions.length === 0 ? -1 : Math.min(focused, suggestions.length - 1);
  const documentOf = useCallback((id: string) => documents.find((document) => document.id === id), [documents]);

  const answer = useCallback(
    (suggestion: LinkSuggestion, confirmed: boolean) => {
      setNotice(null);
      const pair = pairLabel(documentOf(suggestion.sourceId), documentOf(suggestion.targetId));
      answerPair(suggestion, confirmed, {
        onSuccess: (result) => {
          if (result.alreadyDecided) setNotice('That pair was already answered, here or in another tab');
          else if (!result.applied) setNotice('That pair is no longer in your graph, so nothing was saved');
          else setNotice(confirmed ? `Marked as the same person: ${pair}` : `Not the same person: ${pair}`);
        },
      });
    },
    [answerPair, documentOf],
  );

  // One pair is always selected, so the keyboard has somewhere to start and the
  // eye has a place to land. J and K move, Y and N answer, and typing in a field
  // is left alone.
  useEffect(() => {
    if (suggestions.length === 0) return;
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) return;
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      const current = suggestions[activeIndex];
      if (!current) return;
      switch (event.key) {
        case 'j':
        case 'ArrowDown':
          event.preventDefault();
          setFocused(Math.min(activeIndex + 1, suggestions.length - 1));
          break;
        case 'k':
        case 'ArrowUp':
          event.preventDefault();
          setFocused(Math.max(activeIndex - 1, 0));
          break;
        case 'y':
          event.preventDefault();
          answer(current, true);
          break;
        case 'n':
          event.preventDefault();
          answer(current, false);
          break;
        default:
          break;
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [suggestions, activeIndex, answer]);

  // Keep the selected pair on screen when the keyboard moves through a long list.
  useEffect(() => {
    if (activeIndex < 0) return;
    const card = document.querySelector<HTMLElement>(`[data-pair-index="${activeIndex}"]`);
    // jsdom has no layout, so scrollIntoView is not always there.
    if (typeof card?.scrollIntoView === 'function') card.scrollIntoView({ block: 'nearest' });
  }, [activeIndex]);

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-1 flex-col px-5 py-6 md:px-8 md:py-8">
      <Header
        title="Suggestions"
        description={
          suggestions.length > 0
            ? `${suggestions.length} ${suggestions.length === 1 ? 'pair' : 'pairs'} of your credentials may describe the same person`
            : 'Pairs of your credentials that may describe the same person'
        }
        onRefresh={refetch}
        isRefreshing={isFetching}
        showAdd
      />

      {suggestions.length > 0 && (
        <p className="mt-3 hidden text-xs leading-4 text-ink-3 md:block">
          <Kbd>J</Kbd> <Kbd>K</Kbd> move, <Kbd>Y</Kbd> same person, <Kbd>N</Kbd> not the same
        </p>
      )}

      <div role="status">
        {notice && <p className="mt-6 rounded-lg bg-accent-wash px-4 py-3 text-sm leading-5 text-accent-ink">{notice}</p>}
      </div>

      {/* A refresh that fails used to spin, stop, and say nothing while the old pairs
          stayed on screen looking current. */}
      {error && suggestions.length > 0 && (
        <p role="alert" className="mt-6 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 text-stamp">
          Could not refresh: {error.message}. The pairs below are from your last successful check.
        </p>
      )}

      {isLoading ? (
        <ScoringSkeleton />
      ) : error && suggestions.length === 0 ? (
        <ErrorState title="Suggestions could not be loaded" message={error.message} onRetry={refetch} />
      ) : suggestions.length === 0 ? (
        // An empty list has three ordinary causes and the page cannot tell them apart:
        // the user just answered everything, the graph is too thin to pair, or the
        // scorer is asleep with nothing cached. So the title says nothing about why, and
        // the body explains what makes a pair appear - never "add a credential" alone,
        // which would be wrong for a user who has nothing left to review.
        //
        // The credential count only means anything once the graph has arrived: while it
        // is loading, and for good after it failed, `documents` is empty, and "you have
        // no credentials" would be a lie about the user's account.
        <EmptyState
          title="Nothing to review right now"
          action={
            <div className="flex flex-wrap items-center justify-center gap-3">
              <button onClick={() => refetch()} disabled={isFetching} className={buttonClass('secondary')}>
                {isFetching ? 'Checking' : 'Check again'}
              </button>
              <Link href="/dashboard/upload" className={buttonClass('secondary')}>
                Add a credential
              </Link>
            </div>
          }
        >
          {documents.length > 1 || graphLoading || graphError ? (
            <>
              A pair is only offered when two independent facts agree, so thin matches are held back rather than shown
              for you to reject. Scoring also runs in a service that sleeps when nobody is using it, so an empty list can
              mean it is waking up.
            </>
          ) : (
            <>
              You have {documents.length === 0 ? 'no credentials' : 'one credential'} and a pair needs two. Add another
              and pairs will show up here as soon as two of them agree on the same person.
            </>
          )}
        </EmptyState>
      ) : (
        <div className="mt-8 max-w-4xl space-y-6">
          {suggestions.map((suggestion, index) => (
            <div key={suggestion.pairId} data-pair-index={index} onMouseEnter={() => setFocused(index)}>
              <SuggestionCard
                suggestion={suggestion}
                left={documentOf(suggestion.sourceId)}
                right={documentOf(suggestion.targetId)}
                busy={decidingPairId === suggestion.pairId}
                focused={index === activeIndex}
                error={failedPairId === suggestion.pairId ? decideError?.message : undefined}
                onDecide={(confirmed) => answer(suggestion, confirmed)}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function Kbd({ children }: { children: React.ReactNode }) {
  return (
    <kbd className="rounded border border-line-strong bg-surface px-1.5 py-0.5 font-mono text-[11px] leading-4 text-ink-2">
      {children}
    </kbd>
  );
}

/**
 * Scoring calls a service that sleeps, so the wait can be long. A skeleton keeps
 * the shape of the answer on screen instead of an empty page that reads as "none".
 */
function ScoringSkeleton() {
  return (
    <div className="mt-8 max-w-4xl space-y-6" aria-busy="true">
      <p role="status" className="flex items-center gap-2 text-sm leading-5 text-ink-2">
        Scoring your credentials
        <WakingNotice afterMs={4000} />
      </p>
      {[0, 1].map((card) => (
        <div key={card} aria-hidden className="rounded-xl bg-surface p-5 ring-1 ring-line md:p-6">
          <div className="flex items-start justify-between gap-6">
            <div className="space-y-2">
              <div className="h-2.5 w-24 animate-pulse rounded-full bg-raised" />
              <div className="h-5 w-40 animate-pulse rounded-full bg-raised" />
            </div>
            <div className="h-8 w-16 animate-pulse rounded-lg bg-raised" />
          </div>
          <div className="mt-5 grid gap-4 sm:grid-cols-2">
            {[0, 1].map((side) => (
              <div key={side} className="rounded-xl bg-paper p-4 ring-1 ring-line">
                <div className="h-2.5 w-20 animate-pulse rounded-full bg-raised" />
                <div className="mt-3 h-4 w-32 animate-pulse rounded-full bg-raised" />
                <div className="mt-4 space-y-2">
                  <div className="h-2 w-16 animate-pulse rounded-full bg-raised" />
                  <div className="h-3.5 w-28 animate-pulse rounded-full bg-raised" />
                  <div className="h-2 w-14 animate-pulse rounded-full bg-raised" />
                  <div className="h-3.5 w-24 animate-pulse rounded-full bg-raised" />
                </div>
              </div>
            ))}
          </div>
          <div className="mt-5 space-y-2">
            <div className="h-3 w-2/3 animate-pulse rounded-full bg-raised" />
            <div className="h-3 w-1/2 animate-pulse rounded-full bg-raised" />
          </div>
        </div>
      ))}
    </div>
  );
}
