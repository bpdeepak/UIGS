'use client';

import { useQuery } from '@tanstack/react-query';
import { fetchMe } from '@/lib/api-client';
import { UnauthorizedError } from '@/lib/http';
import { Logo } from '@/components/ui/Logo';
import { ErrorState, Loading } from '@/components/ui/PageState';
import { WakingNotice } from './WakingNotice';

/** Renders the dashboard once there is a session; the query cache sends signed-out users home. */
export function SessionGate({ children }: { children: React.ReactNode }) {
  const me = useQuery({ queryKey: ['me'], queryFn: fetchMe, staleTime: Infinity });

  if (me.isSuccess) return <>{children}</>;

  const leaving = me.error instanceof UnauthorizedError;
  return (
    <div className="flex min-h-screen flex-col">
      <div className="px-5 pt-5">
        <Logo />
      </div>
      {me.isError && !leaving ? (
        <ErrorState title="The server could not be reached" message={me.error.message} onRetry={() => me.refetch()} />
      ) : (
        <Loading label={leaving ? 'Taking you to the start page' : 'Opening your dashboard'}>
          {!leaving && <WakingNotice />}
        </Loading>
      )}
    </div>
  );
}
