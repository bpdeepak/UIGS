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
    <p className="text-sm text-gray-500" role="status">
      The free-tier servers are waking up. This can take up to a minute.
    </p>
  );
}
