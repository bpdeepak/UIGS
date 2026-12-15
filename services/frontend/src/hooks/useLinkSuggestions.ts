'use client';

import { useRef } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CONFIRM_LINK, GET_LINK_SUGGESTIONS, REJECT_LINK, gqlRequest } from '@/lib/graphql-client';
import { ApiError } from '@/lib/http';
import type { LinkSuggestion } from '@/types/graph';

/** The graph engine refuses more than 20 scored pairs per request. */
export const SUGGESTION_LIMIT = 10;

const SUGGESTIONS_KEY = ['link-suggestions', SUGGESTION_LIMIT] as const;

export interface Decision {
  suggestion: LinkSuggestion;
  /** True to record that both are the same person, false to dismiss the pair. */
  confirmed: boolean;
}

export interface DecisionResult {
  /** False when the pair was not in the caller's graph. */
  applied: boolean;
  /** The pair had already been answered, here or in another tab. */
  alreadyDecided: boolean;
}

/**
 * The scorer's suggestions for this user, and the two answers that settle one.
 * Both answers remove the pair from the list, because the server never suggests
 * an answered pair again.
 */
export function useLinkSuggestions() {
  const queryClient = useQueryClient();

  const query = useQuery({
    queryKey: SUGGESTIONS_KEY,
    queryFn: async () => {
      const data = await gqlRequest<{ linkSuggestions: LinkSuggestion[] }>(GET_LINK_SUGGESTIONS, {
        limit: SUGGESTION_LIMIT,
      });
      return data.linkSuggestions;
    },
    // Scoring wakes the intelligence service, so an answer is worth keeping for a while.
    staleTime: 5 * 60 * 1000,
  });

  const mutation = useMutation({
    mutationFn: async ({ suggestion, confirmed }: Decision): Promise<DecisionResult> => {
      const field = confirmed ? 'confirmLink' : 'rejectLink';
      try {
        const data = await gqlRequest<Record<string, boolean>>(confirmed ? CONFIRM_LINK : REJECT_LINK, {
          sourceId: suggestion.sourceId,
          targetId: suggestion.targetId,
        });
        return { applied: data[field] === true, alreadyDecided: false };
      } catch (err) {
        // Answered elsewhere: not a failure, and the pair still leaves the list.
        if (err instanceof ApiError && err.code === 'ALREADY_DECIDED') {
          return { applied: false, alreadyDecided: true };
        }
        throw err;
      }
    },
    onSuccess: (_result, { suggestion }) => {
      queryClient.setQueryData<LinkSuggestion[]>(SUGGESTIONS_KEY, (list) =>
        list ? list.filter((item) => item.pairId !== suggestion.pairId) : [],
      );
      // A confirmed pair becomes a CONFIRMED_SAME edge, so the graph is now stale.
      queryClient.invalidateQueries({ queryKey: ['identity-graph'] });
    },
  });

  // A second click can land before the buttons re-render as disabled, so the
  // guard is a ref rather than the pending flag: one answer per pair at a time.
  const inFlight = useRef(new Set<string>());

  const answer = (suggestion: LinkSuggestion, confirmed: boolean, options?: { onSuccess?: (result: DecisionResult) => void }) => {
    if (inFlight.current.has(suggestion.pairId)) return;
    inFlight.current.add(suggestion.pairId);
    mutation.mutate(
      { suggestion, confirmed },
      {
        onSuccess: options?.onSuccess,
        onSettled: () => inFlight.current.delete(suggestion.pairId),
      },
    );
  };

  return {
    suggestions: query.data ?? [],
    isLoading: query.isPending,
    isFetching: query.isFetching,
    error: query.error,
    refetch: query.refetch,
    answer,
    isDeciding: mutation.isPending,
    /** The pair being saved right now, so only its buttons go quiet. */
    decidingPairId: mutation.isPending ? mutation.variables?.suggestion.pairId : undefined,
    /** The pair whose answer failed, and why. */
    failedPairId: mutation.isError ? mutation.variables?.suggestion.pairId : undefined,
    decideError: mutation.isError ? mutation.error : undefined,
  };
}
