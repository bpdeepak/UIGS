'use client';

import { useQuery } from '@tanstack/react-query';
import { fetchMe } from '@/lib/api-client';
import { WakingNotice } from './WakingNotice';

/** Renders the dashboard once there is a session; the query cache sends signed-out users home. */
export function SessionGate({ children }: { children: React.ReactNode }) {
  const me = useQuery({ queryKey: ['me'], queryFn: fetchMe, staleTime: Infinity });

  if (me.isPending) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-4">
        <div className="animate-spin rounded-full h-12 w-12 border-b-2 border-blue-600" />
        <WakingNotice />
      </div>
    );
  }
  if (me.isError) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-4 p-6 text-center">
        <p className="text-gray-700">Could not reach the server: {me.error.message}</p>
        <button onClick={() => me.refetch()} className="rounded-lg bg-blue-600 px-4 py-2 text-white">
          Try again
        </button>
      </div>
    );
  }
  return <>{children}</>;
}
