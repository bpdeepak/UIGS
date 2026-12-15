'use client';

import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { UnauthorizedError } from '@/lib/http';
import { signInPath } from '@/lib/return-path';

/** Sends the visitor to sign in, remembering the page they were on. */
function endSession(err: Error): void {
  if (err instanceof UnauthorizedError) window.location.assign(signInPath());
}

export function Providers({ children }: { children: React.ReactNode }) {
  const [queryClient] = useState(
    () =>
      new QueryClient({
        // A session that ends mid-click must take the visitor to sign in, not leave
        // them looking at "your answer was not saved".
        queryCache: new QueryCache({ onError: endSession }),
        mutationCache: new MutationCache({ onError: endSession }),
        defaultOptions: {
          queries: {
            staleTime: 60 * 1000,
            refetchOnWindowFocus: false,
            retry: (failures, err) => !(err instanceof UnauthorizedError) && failures < 2,
          },
        },
      })
  );

  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}
