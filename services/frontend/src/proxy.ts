import { NextResponse, type NextRequest } from 'next/server';

// Must match pkg/httpx in the Go services.
const PROXY_SECRET_HEADER = 'x-uigs-proxy-secret';
const PROXY_CLIENT_IP_HEADER = 'x-uigs-client-ip';

/**
 * Tells ingestion who the visitor is. Every request reaches it from this server's
 * address, so the visitor's IP travels in a header, vouched for by a shared secret
 * that callers going straight to ingestion don't have.
 */
export function proxy(request: NextRequest) {
  const headers = new Headers(request.headers);
  // Never forward a visitor's own copies.
  headers.delete(PROXY_SECRET_HEADER);
  headers.delete(PROXY_CLIENT_IP_HEADER);

  const secret = process.env.PROXY_SECRET;
  // Vercel overwrites x-real-ip with the connecting address, so a visitor can't choose it.
  const ip = request.headers.get('x-real-ip');
  if (secret && ip) {
    headers.set(PROXY_SECRET_HEADER, secret);
    headers.set(PROXY_CLIENT_IP_HEADER, ip);
  }
  return NextResponse.next({ request: { headers } });
}

export const config = {
  // Only the routes next.config rewrites to ingestion.
  matcher: ['/api/v1/:path*', '/auth/oidc/:path*'],
};
