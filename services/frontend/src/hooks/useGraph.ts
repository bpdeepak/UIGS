'use client';

import { useMemo } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { gqlRequest, GET_IDENTITY_GRAPH, GET_CONFLICTS, RESOLVE_CONFLICT } from '@/lib/graphql-client';
import { ApiError } from '@/lib/http';
import { useLiveConnected } from './useLiveGraph';
import { toDisputes, toDocuments, toFacts } from '@/lib/identity';
import type { IdentityGraph, Conflict } from '@/types/graph';

interface Choice {
  conflictId: string;
  claimId: string;
}

/** False if someone (another tab, another click) got there first: the refetch shows their choice. */
async function resolveOne({ conflictId, claimId }: Choice): Promise<boolean> {
  try {
    const data = await gqlRequest<{ resolveConflict: boolean }>(RESOLVE_CONFLICT, {
      conflictId,
      preferredClaimId: claimId,
    });
    return data.resolveConflict;
  } catch (err) {
    if (err instanceof ApiError && err.code === 'ALREADY_RESOLVED') return false;
    throw err;
  }
}

/** Only while live updates are down. */
const POLL_MS = 30_000;

const NO_CONFLICTS: Conflict[] = [];

export function useGraph() {
  const queryClient = useQueryClient();
  const live = useLiveConnected();

  const graphQuery = useQuery({
    queryKey: ['identity-graph'],
    queryFn: () => gqlRequest<{ identityGraph: IdentityGraph }>(GET_IDENTITY_GRAPH),
    refetchInterval: live ? false : POLL_MS,
  });

  const conflictsQuery = useQuery({
    queryKey: ['conflicts'],
    queryFn: () => gqlRequest<{ conflicts: Conflict[] }>(GET_CONFLICTS),
    refetchInterval: live ? false : POLL_MS,
  });

  const refetch = () => {
    void queryClient.invalidateQueries({ queryKey: ['identity-graph'] });
    void queryClient.invalidateQueries({ queryKey: ['conflicts'] });
  };

  const resolveMutation = useMutation({
    mutationFn: async (choices: Choice[]) => {
      // A dispute can span several conflicts: settle them all, then report the
      // first failure, so one refusal does not hide the choices that did save.
      const results = await Promise.allSettled(choices.map(resolveOne));
      const failed = results.find((result) => result.status === 'rejected');
      if (failed) throw failed.reason;
      return results.some((result) => result.status === 'fulfilled' && result.value);
    },
    onSettled: refetch,
  });

  const graph = graphQuery.data?.identityGraph;
  const conflicts = conflictsQuery.data?.conflicts ?? NO_CONFLICTS;
  const documents = useMemo(() => toDocuments(graph), [graph]);
  const facts = useMemo(() => toFacts(documents, conflicts, graph), [documents, conflicts, graph]);

  const disputes = useMemo(() => toDisputes(conflicts), [conflicts]);

  return {
    graph,
    conflicts,
    disputes,
    documents,
    facts,
    isLoading: graphQuery.isLoading || conflictsQuery.isLoading,
    isFetching: graphQuery.isFetching || conflictsQuery.isFetching,
    // Nothing to show at all: the page owns the empty and error states.
    error: (!graph && graphQuery.error) || (!conflictsQuery.data && conflictsQuery.error) || null,
    // A refresh that failed while the last good data is still on screen. Without
    // this the screen silently shows an old graph, which is how a dead refresh
    // looked like a working one: the retest clicked Refresh, the request failed,
    // and nothing on the page said so.
    refreshError: graph || conflictsQuery.data ? (graphQuery.error ?? conflictsQuery.error ?? null) : null,
    refetch,
    resolve: resolveMutation.mutate,
    isResolving: resolveMutation.isPending,
    resolveError: resolveMutation.error,
  };
}
