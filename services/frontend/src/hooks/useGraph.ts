'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { gqlRequest, GET_IDENTITY_GRAPH, GET_CONFLICTS, RESOLVE_CONFLICT } from '@/lib/graphql-client';
import { ApiError } from '@/lib/http';
import type { IdentityGraph, Conflict } from '@/types/graph';

interface ResolveArgs {
  conflictId: string;
  preferredClaimId: string;
}

export function useGraph() {
  const queryClient = useQueryClient();

  const graphQuery = useQuery({
    queryKey: ['identity-graph'],
    queryFn: () => gqlRequest<{ identityGraph: IdentityGraph }>(GET_IDENTITY_GRAPH),
    refetchInterval: 30000,
  });

  const conflictsQuery = useQuery({
    queryKey: ['conflicts'],
    queryFn: () => gqlRequest<{ conflicts: Conflict[] }>(GET_CONFLICTS),
  });

  const refetch = () => {
    queryClient.invalidateQueries({ queryKey: ['identity-graph'] });
    queryClient.invalidateQueries({ queryKey: ['conflicts'] });
  };

  const resolveMutation = useMutation({
    mutationFn: (args: ResolveArgs) =>
      gqlRequest<{ resolveConflict: boolean }>(RESOLVE_CONFLICT, { ...args }).catch((err) => {
        // Someone (another tab, another click) got there first: the refetch shows their choice.
        if (err instanceof ApiError && err.code === 'ALREADY_RESOLVED') return { resolveConflict: false };
        throw err;
      }),
    onSettled: refetch,
  });

  return {
    graph: graphQuery.data?.identityGraph,
    conflicts: conflictsQuery.data?.conflicts ?? [],
    isLoading: graphQuery.isLoading,
    isFetching: graphQuery.isFetching || conflictsQuery.isFetching,
    isError: graphQuery.isError,
    error: graphQuery.error,
    refetch,
    resolveConflict: resolveMutation.mutate,
    isResolving: resolveMutation.isPending,
    resolveError: resolveMutation.error,
  };
}
