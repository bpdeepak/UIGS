import type { NextConfig } from 'next';

// Read at build time. Proxying through this origin keeps session cookies first-party.
const ingestionOrigin = process.env.INGESTION_ORIGIN ?? 'http://localhost:8081';
const graphOrigin = process.env.GRAPH_ORIGIN ?? 'http://localhost:8082';

const nextConfig: NextConfig = {
  output: 'standalone',
  async rewrites() {
    return [
      { source: '/api/v1/:path*', destination: `${ingestionOrigin}/api/v1/:path*` },
      // Google sends the browser back here, so its cookies must belong to this origin too.
      { source: '/auth/oidc/:path*', destination: `${ingestionOrigin}/auth/oidc/:path*` },
      { source: '/graphql', destination: `${graphOrigin}/graphql` },
      { source: '/api/graph/events', destination: `${graphOrigin}/events` },
      { source: '/api/graph/health', destination: `${graphOrigin}/health` },
    ];
  },
};

export default nextConfig;
