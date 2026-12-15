'use client';

import { useState } from 'react';
import { Header } from '@/components/layout/Header';
import { SuggestionCard } from '@/components/suggestions/SuggestionCard';
import { WakingNotice } from '@/components/session/WakingNotice';
import { EmptyState, ErrorState, Loading } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';
import { useGraph } from '@/hooks/useGraph';
import { useLinkSuggestions } from '@/hooks/useLinkSuggestions';
import { pairLabel } from '@/lib/links';
import type { LinkSuggestion } from '@/types/graph';

export function SuggestionsView() {
  const { documents } = useGraph();
  const { suggestions, isLoading, isFetching, error, refetch, answer: answerPair, decidingPairId, failedPairId, decideError } =
    useLinkSuggestions();
  const [notice, setNotice] = useState<string | null>(null);

  const documentOf = (id: string) => documents.find((document) => document.id === id);

  const answer = (suggestion: LinkSuggestion, confirmed: boolean) => {
    setNotice(null);
    const pair = pairLabel(documentOf(suggestion.sourceId), documentOf(suggestion.targetId));
    answerPair(suggestion, confirmed, {
      onSuccess: (result) => {
        if (result.alreadyDecided) setNotice('That pair was already answered, here or in another tab');
        else if (!result.applied) setNotice('That pair is no longer in your graph, so nothing was saved');
        else setNotice(confirmed ? `Marked as the same person: ${pair}` : `Not the same person: ${pair}`);
      },
    });
  };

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

      <div role="status">
        {notice && <p className="mt-6 rounded-lg bg-accent-wash px-4 py-3 text-sm leading-5 text-accent-ink">{notice}</p>}
      </div>

      {isLoading ? (
        <Loading label="Scoring your credentials">
          <WakingNotice />
        </Loading>
      ) : error ? (
        <ErrorState title="Suggestions could not be loaded" message={error.message} onRetry={refetch} />
      ) : suggestions.length === 0 ? (
        <EmptyState
          title="Nothing to review"
          action={
            <button onClick={() => refetch()} disabled={isFetching} className={buttonClass('secondary')}>
              {isFetching ? 'Checking' : 'Check again'}
            </button>
          }
        >
          Nothing in your graph has enough in common to suggest yet. A pair is only offered when the scorer is confident
          and two independent facts agree, such as a name and a date of birth, so thin matches are held back rather than
          shown for you to reject. Scoring also runs in a service that sleeps when nobody is using it, so an empty list
          can mean it is waking up.
        </EmptyState>
      ) : (
        <div className="mt-8 max-w-4xl space-y-6">
          {suggestions.map((suggestion) => (
            <SuggestionCard
              key={suggestion.pairId}
              suggestion={suggestion}
              left={documentOf(suggestion.sourceId)}
              right={documentOf(suggestion.targetId)}
              busy={decidingPairId === suggestion.pairId}
              error={failedPairId === suggestion.pairId ? decideError?.message : undefined}
              onDecide={(confirmed) => answer(suggestion, confirmed)}
            />
          ))}
        </div>
      )}
    </div>
  );
}
