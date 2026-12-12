'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { ArrowRight } from 'lucide-react';
import { signInDemo, wakeGraphEngine } from '@/lib/api-client';
import { WakingNotice } from './WakingNotice';

export function TryDemoButton() {
  const router = useRouter();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const start = async () => {
    setPending(true);
    setError(null);
    wakeGraphEngine(); // wake both services in parallel rather than one after the other
    try {
      await signInDemo();
      router.push('/dashboard');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not start the demo');
      setPending(false);
    }
  };

  return (
    <div className="flex flex-col items-center gap-3">
      <button
        onClick={start}
        disabled={pending}
        className="inline-flex items-center gap-2 px-8 py-4 bg-blue-600 hover:bg-blue-700 disabled:opacity-70 text-white font-medium rounded-xl transition-colors text-lg"
      >
        {pending ? 'Starting the demo…' : 'Try the demo'}
        <ArrowRight size={20} />
      </button>
      {pending && <WakingNotice afterMs={3000} />}
      {error && (
        <p role="alert" className="text-sm text-red-300">
          {error}
        </p>
      )}
    </div>
  );
}
