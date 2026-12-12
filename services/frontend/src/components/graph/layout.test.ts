import { describe, expect, it } from 'vitest';
import type { IdentityDocument } from '@/lib/identity';
import { radialLayout } from './layout';

function documents(claimCounts: number[]): IdentityDocument[] {
  return claimCounts.map((n, d) => ({
    id: `d${d}`,
    type: 'Credential',
    issuer: `Issuer ${d}`,
    issuerId: `did:${d}`,
    expired: false,
    ink: '#000',
    claims: Array.from({ length: n }, (_, c) => ({ id: `d${d}c${c}`, attribute: `a${c}`, value: 'v' })),
  }));
}

describe('radialLayout', () => {
  it('places every claim once', () => {
    const docs = documents([3, 7, 1]);
    const { documents: placed, claims } = radialLayout(docs, 'full');
    expect(placed.size).toBe(3);
    expect(claims.map((c) => c.id).sort()).toEqual(docs.flatMap((d) => d.claims.map((c) => c.id)).sort());
  });

  it('keeps labels on the same side from touching, even in a crowded graph', () => {
    const { claims } = radialLayout(documents([9, 9, 9, 9, 9, 9, 9, 9, 9, 9]), 'full');
    for (const a of claims) {
      for (const b of claims) {
        if (a !== b && a.side === b.side) expect(Math.abs(a.y - b.y)).toBeGreaterThanOrEqual(40 - 1e-9);
      }
    }
  });

  it('gives the same positions every time', () => {
    const docs = documents([4, 2]);
    expect(radialLayout(docs, 'full')).toEqual(radialLayout(docs, 'full'));
  });
});
