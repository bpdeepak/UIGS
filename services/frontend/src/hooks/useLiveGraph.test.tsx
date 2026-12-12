import { QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { json, mockApi, newQueryClient } from '@/test/utils';
import { useLiveConnected, useLiveGraph } from './useLiveGraph';

/** Stands in for the browser's EventSource; tests drive it by hand. */
class FakeEventSource {
  static instances: FakeEventSource[] = [];
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readyState = FakeEventSource.CONNECTING;
  onerror: (() => void) | null = null;
  closed = false;
  private listeners = new Map<string, (() => void)[]>();

  constructor(readonly url: string) {
    FakeEventSource.instances.push(this);
  }
  addEventListener(type: string, listener: () => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  close() {
    this.closed = true;
    this.readyState = FakeEventSource.CLOSED;
  }
  emit(type: string) {
    this.readyState = FakeEventSource.OPEN;
    act(() => this.listeners.get(type)?.forEach((l) => l()));
  }
  fail(readyState: number) {
    this.readyState = readyState;
    act(() => this.onerror?.());
  }
}

const latest = () => FakeEventSource.instances.at(-1)!;

function setup() {
  const queryClient = newQueryClient();
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries');
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
  const hook = renderHook(
    () => {
      useLiveGraph();
      return useLiveConnected();
    },
    { wrapper },
  );
  const refetched = () => invalidate.mock.calls.map(([filters]) => filters?.queryKey?.[0]);
  return { hook, invalidate, refetched };
}

describe('useLiveGraph', () => {
  beforeEach(() => {
    FakeEventSource.instances = [];
    vi.stubGlobal('EventSource', FakeEventSource);
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('refetches the graph, conflicts and activity on each change', () => {
    const { hook, refetched } = setup();
    expect(latest().url).toBe('/api/graph/events');
    expect(hook.result.current).toBe(false);

    latest().emit('ready');
    expect(hook.result.current).toBe(true);
    expect(refetched()).toEqual([]);

    latest().emit('graph');
    expect(refetched()).toEqual(['identity-graph', 'conflicts', 'activity']);
  });

  it('leaves retrying to the browser while it is reconnecting', () => {
    const { hook } = setup();
    latest().emit('ready');
    latest().fail(FakeEventSource.CONNECTING);
    expect(hook.result.current).toBe(false);
    expect(FakeEventSource.instances).toHaveLength(1);
  });

  it('renews the session and reconnects when the server refuses the stream', async () => {
    const api = mockApi({ '/api/v1/auth/me': () => json(200, { user_id: 'u' }) });
    const { hook, refetched } = setup();
    latest().fail(FakeEventSource.CLOSED);

    await act(() => vi.advanceTimersByTimeAsync(2000));
    expect(api).toHaveBeenCalledWith('/api/v1/auth/me', undefined);
    expect(FakeEventSource.instances).toHaveLength(2);

    latest().emit('ready');
    expect(hook.result.current).toBe(true);
    // Changes during the outage were never pushed.
    expect(refetched()).toEqual(['identity-graph', 'conflicts', 'activity']);
  });

  it('stops when the session has ended', async () => {
    mockApi({ '/api/v1/auth/me': () => json(401, {}), '/api/v1/auth/refresh': () => json(401, {}) });
    setup();
    latest().fail(FakeEventSource.CLOSED);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(FakeEventSource.instances).toHaveLength(1);
  });

  it('reconnects a stream that has gone silent', async () => {
    mockApi({ '/api/v1/auth/me': () => json(200, { user_id: 'u' }) });
    setup();
    const first = latest();
    first.emit('ready');

    await act(() => vi.advanceTimersByTimeAsync(40_000));
    first.emit('ping');
    await act(() => vi.advanceTimersByTimeAsync(40_000));
    expect(first.closed).toBe(false); // pings keep it alive

    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(first.closed).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(2000));
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  it('closes the stream when the dashboard unmounts', () => {
    const { hook } = setup();
    hook.unmount();
    expect(latest().closed).toBe(true);
  });
});
