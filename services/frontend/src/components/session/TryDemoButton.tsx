'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { useQueryClient } from '@tanstack/react-query';
import { signInDemo, wakeGraphEngine } from '@/lib/api-client';
import { buttonClass } from '@/components/ui/button';
import { WakingNotice } from './WakingNotice';

export function TryDemoButton() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const start = async () => {
    setPending(true);
    setError(null);
    wakeGraphEngine(); // wake both services in parallel rather than one after the other
    try {
      await signInDemo();
      queryClient.clear(); // may hold another account's data
      router.push('/dashboard');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not start the demo');
      setPending(false);
    }
  };

  return (
    <div className="flex flex-col items-start gap-3">
      <button onClick={start} disabled={pending} className={buttonClass('primary', 'lg')}>
        {pending ? 'Starting the demo' : 'Try the demo'}
      </button>
      {pending && <WakingNotice afterMs={3000} />}
      {error && (
        <p role="alert" className="text-sm leading-5 text-stamp">
          {error}
        </p>
      )}
    </div>
  );
}
