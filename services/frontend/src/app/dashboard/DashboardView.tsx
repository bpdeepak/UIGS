'use client';

import Link from 'next/link';
import { ArrowRight } from 'lucide-react';
import { AssistantPanel } from '@/components/assistant/AssistantPanel';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { SinceLastVisit } from '@/components/dashboard/SinceLastVisit';
import { GraphView } from '@/components/graph/GraphView';
import { Header } from '@/components/layout/Header';
import { FactTable } from '@/components/profile/FactTable';
import { WakingNotice } from '@/components/session/WakingNotice';
import { EmptyState, ErrorState, Loading } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';
import { useGraph } from '@/hooks/useGraph';
import { attributeLabel, displayValue, type Dispute } from '@/lib/identity';
import { usePrivacy } from '@/components/privacy/Privacy';

export function DashboardView() {
  const { graph, documents, conflicts, disputes, facts, isLoading, isFetching, error, refreshError, refetch } = useGraph();
  const claimCount = documents.reduce((n, d) => n + d.claims.length, 0);
  const expired = documents.filter((d) => d.expired).length;

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-1 flex-col px-5 py-6 md:px-8 md:py-8">
      <Header title="Dashboard" onRefresh={refetch} isRefreshing={isFetching} showAdd />

      {refreshError && (
        <p role="alert" className="mt-4 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 text-stamp">
          Could not refresh: {refreshError.message.replace(/\.$/, '')}. Everything below is from your last successful check.
        </p>
      )}

      {!isLoading && !error && graph && documents.length > 0 && <SinceLastVisit />}

      {isLoading ? (
        <Loading label="Loading your credentials">
          <WakingNotice />
        </Loading>
      ) : error ? (
        <ErrorState title="Your credentials could not be loaded" message={error.message} onRetry={refetch} />
      ) : !graph || documents.length === 0 ? (
        <EmptyState
          title="No credentials yet"
          action={
            <Link href="/dashboard/upload" className={buttonClass('primary')}>
              Add credential
            </Link>
          }
        >
          Add a W3C Verifiable Credential to see what it says about you
        </EmptyState>
      ) : (
        <div className="enter">
          <dl className="mt-6 flex flex-wrap gap-x-12 gap-y-4">
            <Figure label="Credentials" value={documents.length} note={expired > 0 ? `${expired} expired` : undefined} />
            <Figure label="Claims" value={claimCount} note={`${facts.length} different facts`} />
            <Figure label="Open conflicts" value={disputes.length} alert={disputes.length > 0} />
          </dl>

          {disputes.length > 0 && <ConflictNotice disputes={disputes} />}

          <section aria-labelledby="documents" className="mt-8">
            <h2 id="documents" className="text-lg leading-6 font-medium">
              Your credentials
            </h2>
            <div className="mt-4 grid grid-cols-[repeat(auto-fill,minmax(264px,1fr))] items-start gap-4 max-sm:-mx-5 max-sm:flex max-sm:snap-x max-sm:scroll-px-5 max-sm:overflow-x-auto max-sm:px-5 max-sm:pb-6">
              {documents.map((document) => (
                <CredentialDocument key={document.id} document={document} maxClaims={3} className="max-sm:w-[280px] max-sm:shrink-0 max-sm:snap-start" />
              ))}
            </div>
          </section>

          <div className="mt-10 grid items-start gap-x-6 gap-y-10 xl:grid-cols-[3fr_2fr]">
            <section aria-labelledby="profile">
              <h2 id="profile" className="text-lg leading-6 font-medium">
                What they say about you
              </h2>
              <div className="mt-4 overflow-hidden rounded-xl bg-surface ring-1 ring-line">
                <FactTable facts={facts} />
              </div>
            </section>

            <section aria-labelledby="graph" className="min-w-0 xl:sticky xl:top-8">
              <div className="flex items-baseline justify-between">
                <h2 id="graph" className="text-lg leading-6 font-medium">
                  Identity graph
                </h2>
                <Link
                  href="/dashboard/graph"
                  className="inline-flex items-center gap-1.5 rounded-sm text-sm font-medium text-accent-ink hover:text-accent-ink"
                >
                  Open full size
                  <ArrowRight aria-hidden size={16} strokeWidth={1.5} />
                </Link>
              </div>
              <GraphView
                graph={graph}
                documents={documents}
                conflicts={conflicts}
                facts={facts}
                compact
                className="mt-4 min-h-[480px] overflow-hidden rounded-xl bg-surface ring-1 ring-line"
              />
            </section>
          </div>

          <AssistantPanel className="mt-10" />
        </div>
      )}
    </div>
  );
}

function Figure({ label, value, note, alert }: { label: string; value: number; note?: string; alert?: boolean }) {
  return (
    <div>
      <dt className="text-sm leading-5 text-ink-2">{label}</dt>
      <dd className="mt-1 flex items-baseline gap-2">
        <span className={`text-[32px] leading-9 font-medium tabular-nums ${alert ? 'text-stamp' : ''}`}>{value}</span>
        {note && <span className="text-sm leading-5 text-ink-3">{note}</span>}
      </dd>
    </div>
  );
}

function ConflictNotice({ disputes }: { disputes: Dispute[] }) {
  const [first] = disputes;
  const { revealed } = usePrivacy();
  const attributes = new Set(disputes.map((d) => d.attribute)).size;
  return (
    <Link
      href="/dashboard/conflicts"
      className="group mt-6 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 rounded-xl bg-stamp-wash px-5 py-4 ring-1 ring-stamp/25 transition-colors duration-150 hover:ring-stamp/50"
    >
      <span className="min-w-0 text-sm leading-5">
        <span className="font-medium text-stamp">
          {attributes === 1
            ? `Your credentials disagree on ${attributeLabel(first.attribute).toLowerCase()}`
            : `Your credentials disagree on ${attributes} facts`}
        </span>
        <span className="mt-0.5 block break-words text-ink-2">
          {attributes === 1
            ? first.sides.map((s) => displayValue(first.attribute, s.value, revealed)).join(' or ')
            : [...new Set(disputes.map((d) => attributeLabel(d.attribute)))].join(', ')}
        </span>
      </span>
      <span className="inline-flex items-center gap-1.5 text-sm font-medium text-stamp">
        Review
        <ArrowRight aria-hidden size={16} strokeWidth={1.5} />
      </span>
    </Link>
  );
}
