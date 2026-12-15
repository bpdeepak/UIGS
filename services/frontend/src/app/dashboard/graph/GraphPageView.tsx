'use client';

import Link from 'next/link';
import { Header } from '@/components/layout/Header';
import { GraphView } from '@/components/graph/GraphView';
import { WakingNotice } from '@/components/session/WakingNotice';
import { EmptyState, ErrorState, Loading } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';
import { useGraph } from '@/hooks/useGraph';

export function GraphPageView() {
  const { graph, documents, conflicts, facts, isLoading, isFetching, error, refreshError, refetch } = useGraph();

  return (
    <div className="flex flex-1 flex-col md:h-screen">
      <div className="px-5 py-6 md:px-8 md:pt-8">
        <Header
          title="Identity graph"
          description="You in the centre, then each credential, then what it claims"
          onRefresh={refetch}
          isRefreshing={isFetching}
          showAdd
        />
      </div>

      <div className="flex min-h-0 flex-1 flex-col border-t border-line bg-surface">
        {refreshError && (
          <p role="alert" className="mx-5 mt-4 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 text-stamp md:mx-8">
            Could not refresh: {refreshError.message.replace(/\.$/, '')}. The graph below is from your last successful check.
          </p>
        )}
        {isLoading ? (
          <Loading label="Loading your graph">
            <WakingNotice />
          </Loading>
        ) : error && !graph ? (
          <ErrorState title="Your graph could not be loaded" message={error.message} onRetry={refetch} />
        ) : !graph || documents.length === 0 ? (
          <EmptyState
            title="Your graph is empty"
            action={
              <Link href="/dashboard/upload" className={buttonClass('primary')}>
                Add credential
              </Link>
            }
          >
            Add a credential and its claims will appear around you
          </EmptyState>
        ) : (
          <GraphView graph={graph} documents={documents} conflicts={conflicts} facts={facts} className="min-h-0 flex-1" />
        )}
      </div>
    </div>
  );
}
