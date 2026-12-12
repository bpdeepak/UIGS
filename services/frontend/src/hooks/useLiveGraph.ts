'use client';

import { useEffect, useSyncExternalStore } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { apiFetch, UnauthorizedError } from '@/lib/http';

const GRAPH_QUERIES = [['identity-graph'], ['conflicts'], ['activity']];
/** The server pings every 20 s; a proxy can keep a dead stream looking open, so silence means reconnect. */
const SILENCE_MS = 45_000;

// Shared so every graph query knows whether polling is still needed.
let connected = false;
const listeners = new Set<() => void>();
function setConnected(value: boolean) {
  if (connected === value) return;
  connected = value;
  listeners.forEach((notify) => notify());
}
function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => listeners.delete(notify);
}

/** Whether the graph engine is pushing changes to this tab right now. */
export function useLiveConnected(): boolean {
  return useSyncExternalStore(subscribe, () => connected, () => false);
}

/** Keeps one event stream open while the dashboard is, and refetches the graph when it changes. */
export function useLiveGraph() {
  const queryClient = useQueryClient();

  useEffect(() => {
    let source: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let attempts = 0;
    let stopped = false;
    let lastHeard = Date.now();
    const heard = () => {
      lastHeard = Date.now();
    };

    const refetch = () => GRAPH_QUERIES.forEach((queryKey) => queryClient.invalidateQueries({ queryKey }));

    const open = () => {
      source = new EventSource('/api/graph/events');
      lastHeard = Date.now();
      source.addEventListener('ping', heard);
      source.addEventListener('ready', () => {
        heard();
        // Changes made while the stream was down were never pushed.
        if (attempts > 0) refetch();
        attempts = 0;
        setConnected(true);
      });
      source.addEventListener('graph', () => {
        heard();
        refetch();
      });
      source.onerror = () => {
        setConnected(false);
        // CONNECTING means the browser is already retrying; CLOSED means it gave up, usually on a 401.
        if (source?.readyState === EventSource.CLOSED) restart();
      };
    };

    const restart = () => {
      source?.close();
      source = null;
      setConnected(false);
      attempts += 1;
      retry = setTimeout(reconnect, Math.min(30_000, 1000 * 2 ** attempts));
    };

    const watchdog = setInterval(() => {
      if (source && Date.now() - lastHeard > SILENCE_MS) restart();
    }, 5_000);

    const reconnect = async () => {
      try {
        await apiFetch('/api/v1/auth/me'); // renews an expired access token
      } catch (err) {
        if (err instanceof UnauthorizedError) return; // the page's own queries handle signing out
      }
      if (!stopped) open();
    };

    open();
    return () => {
      stopped = true;
      clearTimeout(retry);
      clearInterval(watchdog);
      source?.close();
      setConnected(false);
    };
  }, [queryClient]);
}
