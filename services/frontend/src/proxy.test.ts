import { NextRequest } from 'next/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { proxy } from './proxy';

/** The request headers proxy() forwards to the rewrite. */
function forwarded(headers: Record<string, string>) {
  const response = proxy(new NextRequest('https://uigs.example/api/v1/auth/login', { headers }));
  const out = new Map<string, string>();
  for (const name of ['x-uigs-proxy-secret', 'x-uigs-client-ip']) {
    const value = response.headers.get(`x-middleware-request-${name}`);
    if (value !== null) out.set(name, value);
  }
  return Object.fromEntries(out);
}

describe('proxy', () => {
  afterEach(() => vi.unstubAllEnvs());

  it('vouches for the visitor IP Vercel saw', () => {
    vi.stubEnv('PROXY_SECRET', 'shared-secret');
    expect(forwarded({ 'x-real-ip': '203.0.113.7' })).toEqual({
      'x-uigs-proxy-secret': 'shared-secret',
      'x-uigs-client-ip': '203.0.113.7',
    });
  });

  it('drops a visitor’s own copies of the headers', () => {
    vi.stubEnv('PROXY_SECRET', '');
    expect(forwarded({ 'x-uigs-proxy-secret': 'guess', 'x-uigs-client-ip': '198.51.100.1' })).toEqual({});
  });

  it('replaces forged headers with its own', () => {
    vi.stubEnv('PROXY_SECRET', 'shared-secret');
    expect(forwarded({ 'x-real-ip': '203.0.113.7', 'x-uigs-client-ip': '198.51.100.1' })['x-uigs-client-ip']).toBe('203.0.113.7');
  });
});
