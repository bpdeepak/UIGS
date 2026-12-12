import type { IdentityDocument } from '@/lib/identity';

export interface Point {
  x: number;
  y: number;
}

export interface PlacedClaim extends Point {
  id: string;
  side: 'left' | 'right';
}

const RINGS = {
  full: { document: { x: 250, y: 190 }, claim: { x: 470, y: 400 } },
  // Claims are unlabelled dots here, so they can sit close.
  compact: { document: { x: 138, y: 138 }, claim: { x: 218, y: 218 } },
};
const GAP = 1; // claim-widths left empty between neighbouring documents
const MIN_SPAN = 4; // keeps the cards of documents with few claims from overlapping
const LABEL_HEIGHT = 40;

/**
 * You in the middle, documents on an inner ring, each document's claims fanned outside it.
 * Fixed positions, not a physics layout: labels never overlap and nothing moves on refresh.
 */
export function radialLayout(documents: IdentityDocument[], size: keyof typeof RINGS) {
  const ring = RINGS[size];
  const slots = documents.reduce((n, d) => n + Math.max(d.claims.length, MIN_SPAN) + GAP, 0);
  const step = (2 * Math.PI) / Math.max(slots, 1);
  // Tall enough for the crowded sides, where labels stack vertically.
  const spread = Math.max(1, slots / 26);
  const placedDocuments = new Map<string, Point>();
  const placedClaims: PlacedClaim[] = [];

  let angle = -Math.PI / 2 + step / 2;
  for (const doc of documents) {
    const span = Math.max(doc.claims.length, MIN_SPAN);
    const middle = angle + (step * (span - 1)) / 2;
    placedDocuments.set(doc.id, {
      x: ring.document.x * spread * Math.cos(middle),
      y: ring.document.y * spread * Math.sin(middle),
    });
    const offset = (span - doc.claims.length) / 2;
    doc.claims.forEach((claim, i) => {
      const a = angle + step * (i + offset);
      placedClaims.push({
        id: claim.id,
        x: ring.claim.x * spread * Math.cos(a),
        y: ring.claim.y * spread * Math.sin(a),
        side: Math.cos(a) < 0 ? 'left' : 'right',
      });
    });
    angle += step * (span + GAP);
  }
  if (size === 'full') separateLabels(placedClaims);
  return { documents: placedDocuments, claims: placedClaims };
}

/** Pushes labels on the same side apart vertically, away from the middle, until none touch. */
function separateLabels(claims: PlacedClaim[]) {
  for (const side of ['left', 'right']) {
    const column = claims.filter((c) => c.side === side);
    for (const direction of [1, -1]) {
      const half = column.filter((c) => (direction === 1 ? c.y >= 0 : c.y < 0));
      half.sort((a, b) => direction * (a.y - b.y));
      if (direction === -1 && half[0]) {
        const below = Math.min(...column.filter((c) => c.y >= 0).map((c) => c.y));
        half[0].y = Math.min(half[0].y, below - LABEL_HEIGHT);
      }
      for (let i = 1; i < half.length; i++) {
        const limit = half[i - 1].y + direction * LABEL_HEIGHT;
        half[i].y = direction === 1 ? Math.max(half[i].y, limit) : Math.min(half[i].y, limit);
      }
    }
  }
}
