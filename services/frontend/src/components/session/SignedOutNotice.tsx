'use client';

import { useSearchParams } from 'next/navigation';

/** Explains why an expired session landed here. Needs a Suspense boundary. */
export function SignedOutNotice() {
  if (useSearchParams().get('signedOut') !== '1') return null;
  return (
    <p role="status" className="border-b border-line bg-surface px-5 py-3 text-center text-sm leading-5 text-ink-2">
      You are signed out. Start the demo to open the dashboard.
    </p>
  );
}
