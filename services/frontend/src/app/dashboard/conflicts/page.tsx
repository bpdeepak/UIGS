'use client';

import { Header } from '@/components/layout/Header';
import { ConflictPanel } from '@/components/conflicts/ConflictPanel';
import { useGraph } from '@/hooks/useGraph';

export default function ConflictsPage() {
  const { conflicts, isLoading, isFetching, refetch, resolveConflict, isResolving, resolveError } = useGraph();

  return (
    <div className="h-screen flex flex-col">
      <Header
        title="Conflicts"
        onRefresh={refetch}
        isRefreshing={isFetching}
      />

      <div className="flex-1 p-6">
        {resolveError && (
          <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-sm text-red-700">
            {resolveError.message}
          </p>
        )}
        {isLoading ? (
          <div className="flex items-center justify-center h-64">
            <div className="animate-spin rounded-full h-12 w-12 border-b-2 border-blue-600" />
          </div>
        ) : (
          <ConflictPanel
            conflicts={conflicts}
            disabled={isResolving}
            onResolve={(conflictId, preferredClaimId) => resolveConflict({ conflictId, preferredClaimId })}
          />
        )}
      </div>
    </div>
  );
}
