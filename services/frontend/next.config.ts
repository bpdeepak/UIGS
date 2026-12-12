import type { NextConfig } from 'next';

// Read at build time. Proxying through this origin keeps session cookies first-party.
const ingestionOrigin = process.env.INGESTION_ORIGIN ?? 'http://localhost:8081';
const graphOrigin = process.env.GRAPH_ORIGIN ?? 'http://localhost:8082';

const nextConfig: NextConfig = {
  output: 'standalone',
  async rewrites() {
    return [
      { source: '/api/v1/:path*', destination: `${ingestionOrigin}/api/v1/:path*` },
      { source: '/graphql', destination: `${graphOrigin}/graphql` },
      { source: '/api/graph/health', destination: `${graphOrigin}/health` },
    ];
  },
};

export default nextConfig;
