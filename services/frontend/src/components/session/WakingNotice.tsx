'use client';

import { useEffect, useState } from 'react';

/** Shown only when a request is slow, which on the free tier means a server is waking up. */
export function WakingNotice({ afterMs = 4000 }: { afterMs?: number }) {
  const [show, setShow] = useState(false);
  useEffect(() => {
    const id = setTimeout(() => setShow(true), afterMs);
    return () => clearTimeout(id);
  }, [afterMs]);

  if (!show) return null;
  return (
    <p className="enter max-w-sm text-sm leading-5 text-ink-3" role="status">
      The servers sleep when nobody is using them. Waking them can take up to a minute.
    </p>
  );
}
