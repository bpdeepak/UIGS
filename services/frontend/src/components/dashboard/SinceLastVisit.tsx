'use client';

import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Clock } from 'lucide-react';
import { fetchActivity } from '@/lib/api-client';
import {
  formatVisit,
  lastVisitServerSnapshot,
  lastVisitSnapshot,
  markVisited,
  readLastVisit,
  summariseSince,
  summariseText,
  subscribeLastVisit,
} from '@/lib/since-last-visit';

/**
 * A line about what changed while the visitor was away, built from the audit log
 * and the timestamp of their previous visit. It renders nothing when there is
 * nothing to say, and nothing at all on a first visit.
 *
 * "Got it" moves the baseline to now; until then the line keeps describing the
 * visit it was computed for, even as the page re-renders.
 */
export function SinceLastVisit() {
  const since = useSyncExternalStore(subscribeLastVisit, lastVisitSnapshot, lastVisitServerSnapshot);
  const [dismissed, setDismissed] = useState(false);

  // Nothing used to write a baseline except "Got it", so there was never anything to
  // compare against and this line could not render. The first visit writes one, and
  // the end of every visit moves it, so the next visit has something to report.
  useEffect(() => {
    if (readLastVisit() === null) markVisited();
    const onHide = () => markVisited();
    window.addEventListener('pagehide', onHide);
    return () => window.removeEventListener('pagehide', onHide);
  }, []);
  const activity = useQuery({ queryKey: ['activity'], queryFn: fetchActivity, enabled: since !== null });

  const summary = useMemo(
    () => (since && activity.data ? summariseSince(activity.data, since) : null),
    [since, activity.data],
  );

  if (dismissed || !since || !summary) return null;

  return (
    <div className="mt-6 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 rounded-xl bg-accent-wash px-5 py-3 ring-1 ring-accent/20">
      <p className="flex min-w-0 items-center gap-2 text-sm leading-5">
        <Clock aria-hidden size={16} strokeWidth={1.5} className="shrink-0 text-accent-ink" />
        <span className="text-ink-2">
          <span className="font-medium text-ink">Since {formatVisit(summary.since)}: </span>
          <span>{summariseText(summary)}</span>
        </span>
      </p>
      <button
        onClick={() => {
          markVisited();
          setDismissed(true);
        }}
        className="rounded-sm text-sm font-medium text-accent-ink hover:underline"
      >
        Got it
      </button>
    </div>
  );
}
