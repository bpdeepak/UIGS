'use client';

import { useState } from 'react';
import Link from 'next/link';
import { Header } from '@/components/layout/Header';
import { ConflictPanel } from '@/components/conflicts/ConflictPanel';
import { WakingNotice } from '@/components/session/WakingNotice';
import { EmptyState, ErrorState, Loading } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';
import { useGraph } from '@/hooks/useGraph';
import { attributeLabel, displayValue, type Dispute } from '@/lib/identity';
import { usePrivacy } from '@/components/privacy/Privacy';

export function ConflictsView() {
  const { disputes, documents, isLoading, isFetching, error, refetch, resolve, isResolving, resolveError } = useGraph();
  const [kept, setKept] = useState<string | null>(null);
  const { revealed } = usePrivacy();

  const keep = (dispute: Dispute, side: number) => {
    const { value, choices } = dispute.sides[side];
    setKept(null);
    resolve(choices, {
      onSuccess: (changed) =>
        setKept(
          changed
            ? `${attributeLabel(dispute.attribute)} settled as ${displayValue(dispute.attribute, value, revealed)}`
            : `${attributeLabel(dispute.attribute)} was already settled elsewhere`,
        ),
    });
  };

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-1 flex-col px-5 py-6 md:px-8 md:py-8">
      <Header
        title="Conflicts"
        description="Choose which value to keep when two issuers disagree"
        onRefresh={refetch}
        isRefreshing={isFetching}
      />

      <div role="status">
        {kept && <p className="mt-6 rounded-lg bg-accent-wash px-4 py-3 text-sm leading-5 text-accent-ink">{kept}</p>}
      </div>
      {resolveError && (
        <p role="alert" className="mt-6 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 text-stamp">
          Not everything was saved: {resolveError.message}. The list below shows what did.
        </p>
      )}

      {isLoading ? (
        <Loading label="Loading conflicts">
          <WakingNotice />
        </Loading>
      ) : error ? (
        <ErrorState title="Conflicts could not be loaded" message={error.message} onRetry={refetch} />
      ) : disputes.length === 0 ? (
        <EmptyState
          title={documents.length > 0 ? 'No open conflicts' : 'Nothing to compare yet'}
          action={
            documents.length > 0 ? (
              <Link href="/dashboard" className={buttonClass('secondary')}>
                View your profile
              </Link>
            ) : (
              <Link href="/dashboard/upload" className={buttonClass('primary')}>
                Add credential
              </Link>
            )
          }
        >
          {documents.length > 0
            ? 'Nothing in your active credentials is waiting for a decision'
            : 'Conflicts appear once two credentials state different values for the same fact'}
        </EmptyState>
      ) : (
        <div className="mt-8 space-y-14">
          {disputes.map((dispute) => (
            <ConflictPanel
              key={dispute.id}
              dispute={dispute}
              documents={documents}
              disabled={isResolving}
              onKeep={(side) => keep(dispute, side)}
            />
          ))}
        </div>
      )}
    </div>
  );
}
