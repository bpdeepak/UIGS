/**
 * Graph Types for Identity Graph
 */

export type NodeType = 'Fragment' | 'Claim' | 'Credential' | 'Context' | 'User';
export type EdgeType = 'SUPPORTS' | 'CONTRADICTS' | 'LIKELY_SAME' | 'CONFIRMED_SAME' | 'BELONGS_TO';

export interface GraphNode {
  nodeId: string;
  nodeType: NodeType;
  properties: Record<string, unknown>;
  createdAt?: string;
  expiresAt?: string;
}

export interface GraphEdge {
  edgeId: string;
  edgeType: EdgeType;
  sourceId: string;
  targetId: string;
  confidence: number;
  /** On a settled CONTRADICTS edge, the claim the user kept. */
  preferredClaimId?: string | null;
}

export interface IdentityGraph {
  nodes: GraphNode[];
  edges: GraphEdge[];
  nodeCount: number;
  edgeCount: number;
}

export interface Conflict {
  conflictId: string;
  attribute: string;
  claimAId: string;
  claimAValue: string;
  claimBId: string;
  claimBValue: string;
}

/** One signal's share of a link score: the feature, its value for the pair, and its signed weight. */
export interface LinkContribution {
  feature: string;
  value: number;
  weight: number;
}

/** A pair of the caller's credentials the scorer thinks may describe the same person. */
export interface LinkSuggestion {
  pairId: string;
  sourceId: string;
  targetId: string;
  /** Probability that both credentials describe the same person, 0 to 1. */
  score: number;
  contributions: LinkContribution[];
}

export interface ProcessingResult {
  success: boolean;
  messagesProcessed: number;
  errors: string[];
}
