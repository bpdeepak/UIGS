'use client';

import { useQuery } from '@tanstack/react-query';
import { Header } from '@/components/layout/Header';
import { WakingNotice } from '@/components/session/WakingNotice';
import { EmptyState, ErrorState, Loading } from '@/components/ui/PageState';
import { useGraph } from '@/hooks/useGraph';
import { fetchActivity, type AuditEvent } from '@/lib/api-client';
import { attributeLabel, findClaim, formatValue, previewDocument, type IdentityDocument } from '@/lib/identity';

const dayFormat = new Intl.DateTimeFormat('en-GB', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
const timeFormat = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' });

export function ActivityView() {
  const activity = useQuery({ queryKey: ['activity'], queryFn: fetchActivity });
  const { documents } = useGraph();

  // One decision can settle several CONTRADICTS edges at once, and each edge writes
  // its own event: the feed shows the choice once, not once per edge.
  const days = groupByDay(collapseDecisions(activity.data ?? []));

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-1 flex-col px-5 py-6 md:px-8 md:py-8">
      <Header
        title="Activity"
        description="Everything that changed your graph, newest first"
        onRefresh={() => activity.refetch()}
        isRefreshing={activity.isFetching}
      />

      {activity.isPending ? (
        <Loading label="Loading activity">
          <WakingNotice />
        </Loading>
      ) : activity.isError ? (
        <ErrorState title="Activity could not be loaded" message={activity.error.message} onRetry={() => activity.refetch()} />
      ) : days.length === 0 ? (
        <EmptyState title="Nothing has happened yet">Credentials you add and conflicts you settle are listed here</EmptyState>
      ) : (
        <div className="mt-8 max-w-3xl space-y-8">
          {days.map(({ day, events }) => (
            <section key={day} aria-label={day}>
              <h2 className="text-sm leading-5 font-medium text-ink-2">{day}</h2>
              <ol className="mt-2 divide-y divide-line rounded-xl bg-surface ring-1 ring-line">
                {events.map((event) => {
                  const { title, detail } = describe(event, documents);
                  return (
                    <li key={event.event_id} className="flex gap-4 px-5 py-3 text-sm leading-5">
                      <time dateTime={event.created_at} className="w-12 shrink-0 font-mono text-xs leading-5 text-ink-3 tabular-nums">
                        {timeFormat.format(new Date(event.created_at))}
                      </time>
                      <div className="min-w-0">
                        <p className="font-medium">{title}</p>
                        {detail && <p className="break-words text-ink-2">{detail}</p>}
                      </div>
                    </li>
                  );
                })}
              </ol>
            </section>
          ))}
          {activity.data.length >= 100 && <p className="text-xs leading-4 text-ink-3">Showing the latest 100 entries</p>}
        </div>
      )}
    </div>
  );
}

/**
 * Drops the repeated rows a multi-edge conflict resolution leaves behind: settling
 * "date of birth" can resolve four CONTRADICTS edges, and each writes a DECISION
 * event, so the feed showed the same choice four times. Settling every edge is
 * right; showing it four times is not.
 */
export function collapseDecisions(events: AuditEvent[]): AuditEvent[] {
  const seen = new Set<string>();
  return events.filter((event) => {
    if (event.source_type !== 'DECISION') return true;
    const payload = (event.raw_payload ?? {}) as Record<string, unknown>;
    const key = `${String(payload.preferred_claim_id ?? event.event_id)}|${event.created_at.slice(0, 10)}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

function groupByDay(events: AuditEvent[]) {
  const days: { day: string; events: AuditEvent[] }[] = [];
  for (const event of events) {
    const day = dayFormat.format(new Date(event.created_at));
    if (days.at(-1)?.day !== day) days.push({ day, events: [] });
    days.at(-1)!.events.push(event);
  }
  return days;
}

/** One line a person can read, from the raw audit entry. */
export function describe(event: AuditEvent, documents: IdentityDocument[]): { title: string; detail?: string } {
  const payload = (event.raw_payload ?? {}) as Record<string, unknown>;
  switch (event.source_type) {
    case 'VC': {
      try {
        const document = previewDocument(payload, []);
        return { title: `Added ${document.type.toLowerCase()}`, detail: `From ${document.issuer}` };
      } catch {
        return { title: 'Added a credential' };
      }
    }
    case 'OIDC':
      return { title: 'Signed in with Google', detail: typeof payload.email === 'string' ? payload.email : undefined };
    case 'DECISION': {
      const kept = findClaim(documents, String(payload.preferred_claim_id ?? ''));
      if (!kept) return { title: 'Settled a conflict', detail: 'Since replaced in your graph' };
      const { attribute, value } = kept.claim;
      return {
        title: `Settled ${attributeLabel(attribute).toLowerCase()}`,
        // The value the user just chose is shown in full: masking the choice they made
        // a moment ago hides the only thing the row is about.
        detail: `Kept ${formatValue(value)} from ${kept.document.issuer}`,
      };
    }
    case 'LINK': {
      const confirmed = payload.confirmed === true;
      const source = documents.find((document) => document.id === String(payload.source_id ?? ''));
      const target = documents.find((document) => document.id === String(payload.target_id ?? ''));
      const pair = source && target ? `${source.type} and ${target.type}` : 'Two credentials';
      return {
        title: confirmed ? 'Confirmed a match' : 'Rejected a match',
        detail: `${pair} ${confirmed ? 'are the same person' : 'are not the same person'}`,
      };
    }
    case 'RESET': {
      const count = Array.isArray(payload.credentials) ? payload.credentials.length : 0;
      return { title: 'Demo reset', detail: `Replaced with ${count} sample credential${count === 1 ? '' : 's'}` };
    }
    default:
      return { title: 'Manual entry' };
  }
}
