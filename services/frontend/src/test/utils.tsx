import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import { vi } from 'vitest';
import { PrivacyProvider } from '@/components/privacy/Privacy';
import type { Conflict, GraphEdge, GraphNode, IdentityGraph } from '@/types/graph';

export function newQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
}

/** Renders as the dashboard does: a fresh query cache, and private values hidden unless `revealed`. */
export function renderInDashboard(ui: React.ReactElement, { revealed = false } = {}) {
  const queryClient = newQueryClient();
  const wrapped = revealed ? ui : <PrivacyProvider>{ui}</PrivacyProvider>;
  return { queryClient, ...render(<QueryClientProvider client={queryClient}>{wrapped}</QueryClientProvider>) };
}

export interface CredentialFixture {
  id: string;
  type?: string;
  issuer: string;
  issued?: string;
  claims: [id: string, attribute: string, value: string][];
}

/** The graph engine's node and edge lists for a user holding these credentials. */
export function graphOf(credentials: CredentialFixture[], settled: GraphEdge[] = []): IdentityGraph {
  const nodes: GraphNode[] = [{ nodeId: 'user', nodeType: 'User', properties: {} }];
  const edges: GraphEdge[] = [...settled];
  credentials.forEach((c, i) => {
    nodes.push({
      nodeId: c.id,
      nodeType: 'Credential',
      properties: {
        credential_type: c.type ?? 'EmploymentCredential',
        issuer: `did:example:${c.id}`,
        issuer_name: c.issuer,
        issuance_date: c.issued ?? '2024-01-15T00:00:00Z',
        created_at: `2024-01-0${i + 1}`,
      },
    });
    edges.push({ edgeId: `b-${c.id}`, edgeType: 'BELONGS_TO', sourceId: c.id, targetId: 'user', confidence: 1 });
    for (const [id, attribute, value] of c.claims) {
      nodes.push({ nodeId: id, nodeType: 'Claim', properties: { attribute, value } });
      edges.push({ edgeId: `s-${id}`, edgeType: 'SUPPORTS', sourceId: c.id, targetId: id, confidence: 1 });
    }
  });
  return { nodes, edges, nodeCount: nodes.length, edgeCount: edges.length };
}

export const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

type Handler = (body: Record<string, unknown> | undefined) => Response | Promise<Response>;

/**
 * Replaces fetch with the given routes. GraphQL calls are routed by operation:
 * `graphql:identityGraph`, `graphql:conflicts`, `graphql:resolveConflict`,
 * `graphql:linkSuggestions`, `graphql:confirmLink`, `graphql:rejectLink`.
 */
export function mockApi(routes: Record<string, Handler>, graph?: IdentityGraph, conflicts: Conflict[] = []) {
  const all: Record<string, Handler> = {
    'graphql:identityGraph': () => json(200, { data: { identityGraph: graph ?? graphOf([]) } }),
    'graphql:conflicts': () => json(200, { data: { conflicts } }),
    ...routes,
  };
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    let key = path;
    if (path === '/graphql') {
      const query = String(body?.query);
      key = `graphql:${[
        'resolveConflict',
        'identityGraph',
        'conflicts',
        'linkSuggestions',
        'confirmLink',
        'rejectLink',
        'askAssistant',
      ].find((op) => query.includes(op))}`;
    }
    const handler = all[key];
    if (!handler) throw new Error(`unexpected request ${key}`);
    return handler(body);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

/** The bodies sent to one route, in order. */
export function sent(fetchMock: ReturnType<typeof mockApi>, path: string) {
  return fetchMock.mock.calls
    .filter(([input]) => String(input) === path)
    .map(([, init]) => (init?.body ? JSON.parse(String(init.body)) : undefined));
}
