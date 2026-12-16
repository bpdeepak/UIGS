/**
 * GraphQL client for the graph engine. The caller's identity comes from the session cookie.
 */
import { ApiError, postJSON } from './http';

interface GraphQLResponse<T> {
  data?: T;
  errors?: { message: string; extensions?: { code?: string } }[];
}

export interface GqlOptions {
  /** Sent with the request; the graph engine reads X-Reveal-Private from here. */
  headers?: HeadersInit;
  /** Lets a caller stop waiting for an answer that is taking too long. */
  signal?: AbortSignal;
}

export async function gqlRequest<T>(
  query: string,
  variables?: Record<string, unknown>,
  options: GqlOptions = {},
): Promise<T> {
  const res = await postJSON<GraphQLResponse<T>>('/graphql', { query, variables }, options.headers, options.signal);
  if (res.errors?.length) {
    const [first] = res.errors;
    throw new ApiError(first.message, 200, first.extensions?.code);
  }
  return res.data as T;
}

export const GET_IDENTITY_GRAPH = `
  query GetIdentityGraph {
    identityGraph {
      nodeCount
      edgeCount
      nodes {
        nodeId
        nodeType
        properties
      }
      edges {
        edgeId
        edgeType
        sourceId
        targetId
        confidence
        preferredClaimId
      }
    }
  }
`;

export const GET_CONFLICTS = `
  query GetConflicts {
    conflicts {
      conflictId
      attribute
      claimAId
      claimAValue
      claimBId
      claimBValue
    }
  }
`;

export const RESOLVE_CONFLICT = `
  mutation ResolveConflict($conflictId: String!, $preferredClaimId: String!) {
    resolveConflict(conflictId: $conflictId, preferredClaimId: $preferredClaimId)
  }
`;

export const GET_LINK_SUGGESTIONS = `
  query GetLinkSuggestions($limit: Int) {
    linkSuggestions(limit: $limit) {
      pairId
      sourceId
      targetId
      score
      contributions {
        feature
        value
        weight
      }
    }
  }
`;

export const CONFIRM_LINK = `
  mutation ConfirmLink($sourceId: ID!, $targetId: ID!) {
    confirmLink(sourceId: $sourceId, targetId: $targetId)
  }
`;

export const REJECT_LINK = `
  mutation RejectLink($sourceId: ID!, $targetId: ID!) {
    rejectLink(sourceId: $sourceId, targetId: $targetId)
  }
`;

export const ASK_ASSISTANT = `
  mutation AskAssistant($question: String!) {
    askAssistant(question: $question) {
      answer
      provider
      proposals {
        kind
        conflictId
        preferredClaimId
        note
      }
    }
  }
`;
