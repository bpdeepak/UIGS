import { attributeLabel, displayValue, normalizeValue, type IdentityDocument } from './identity';
import type { LinkSuggestion } from '@/types/graph';

/** A fact both credentials state the same way. */
export interface SharedClaim {
  attribute: string;
  value: string;
}

/** What one signal says about a pair, in words. */
export interface Reason {
  feature: string;
  /** The signal in a word or two: "Email address". */
  label: string;
  /** The whole sentence: "The same email address on both". */
  sentence: string;
  /** The signal's value for this pair, 0 to 1. */
  value: number;
  /** Its signed share of the explanation. */
  weight: number;
  /** Bar length, 0 to 1, relative to the strongest signal in the pair. */
  share: number;
}

const percent = (value: number) => `${Math.round(value * 100)}%`;

/**
 * Every feature the scorer can explain, as a label and a sentence.
 * A feature the app does not know is still shown, under its raw name.
 */
const FEATURES: Record<string, { label: string; describe: (value: number) => string }> = {
  email_match: {
    label: 'Email address',
    describe: (v) => (v >= 0.5 ? 'The same email address on both' : 'Different email addresses'),
  },
  phone_match: {
    label: 'Phone number',
    describe: (v) => (v >= 0.5 ? 'The same phone number on both' : 'Different phone numbers'),
  },
  name_similarity: {
    label: 'Name',
    describe: (v) =>
      v >= 0.999 ? 'Exactly the same name' : v >= 0.85 ? `Names are ${percent(v)} alike` : `Names are only ${percent(v)} alike`,
  },
  address_similarity: {
    label: 'Address',
    describe: (v) =>
      v >= 0.999 ? 'The same address' : v > 0 ? `Addresses overlap by ${percent(v)}` : 'Different addresses',
  },
  dob_match: {
    label: 'Date of birth',
    describe: (v) => (v >= 0.5 ? 'The same date of birth' : 'Different dates of birth'),
  },
  shared_issuer: {
    label: 'Issuer',
    describe: (v) => (v >= 0.5 ? 'Issued by the same issuer' : 'Issued by different issuers'),
  },
  issued_together: {
    label: 'Issue date',
    describe: (v) => (v >= 0.5 ? 'Issued within two years of each other' : 'Issued more than two years apart'),
  },
  attribute_overlap: {
    label: 'Shared facts',
    describe: (v) => `They state the same thing for ${percent(v)} of the facts between them`,
  },
};

const canonicalAttribute = (attribute: string) => attribute.toLowerCase().replace(/[\s_-]/g, '');

/** The claims the two credentials agree on, in the order the left one lists them. */
export function sharedClaims(left: IdentityDocument | undefined, right: IdentityDocument | undefined): SharedClaim[] {
  if (!left || !right) return [];
  const theirs = new Set(right.claims.map((claim) => `${canonicalAttribute(claim.attribute)}\u0000${normalizeValue(claim.value)}`));
  const seen = new Set<string>();
  const shared: SharedClaim[] = [];
  for (const claim of left.claims) {
    const key = `${canonicalAttribute(claim.attribute)}\u0000${normalizeValue(claim.value)}`;
    if (!theirs.has(key) || seen.has(key)) continue;
    seen.add(key);
    shared.push({ attribute: claim.attribute, value: claim.value });
  }
  return shared;
}

/**
 * The scorer's explanation as two readable lists: what counts for the pair and
 * what counts against it, strongest first.
 */
export function reasons(suggestion: LinkSuggestion): { supports: Reason[]; against: Reason[] } {
  const known = suggestion.contributions.filter((c) => Math.abs(c.weight) > 0.001);
  const strongest = known.reduce((max, c) => Math.max(max, Math.abs(c.weight)), 0);
  const toReason = (contribution: LinkSuggestion['contributions'][number]): Reason => {
    const feature = FEATURES[contribution.feature];
    return {
      feature: contribution.feature,
      label: feature?.label ?? attributeLabel(contribution.feature),
      sentence: feature ? feature.describe(contribution.value) : percent(contribution.value),
      value: contribution.value,
      weight: contribution.weight,
      share: strongest === 0 ? 0 : Math.abs(contribution.weight) / strongest,
    };
  };
  const sorted = [...known].sort((a, b) => Math.abs(b.weight) - Math.abs(a.weight));
  return {
    supports: sorted.filter((c) => c.weight > 0).map(toReason),
    against: sorted.filter((c) => c.weight < 0).map(toReason),
  };
}

/**
 * How strong the evidence is, in words.
 *
 * These are descriptions, not a cutoff. Whether a pair is worth suggesting at all
 * is the scorer's decision: it applies the threshold and holds back pairs whose
 * evidence is thin, so anything that arrives here already passed. Re-checking a
 * number in the browser would put the pairs it held back straight back on screen.
 */
export function scoreLabel(score: number): string {
  if (score >= 0.95) return 'Very strong match';
  if (score >= 0.85) return 'Strong match';
  if (score >= 0.7) return 'Likely match';
  return 'Weak match';
}

/** The score as a whole percentage, for the number shown beside the bar. */
export function scorePercent(score: number): number {
  return Math.round(Math.max(0, Math.min(1, score)) * 100);
}

/** A one-line summary of the pair for a status message: "Employment credential from Acme". */
export function pairLabel(left: IdentityDocument | undefined, right: IdentityDocument | undefined): string {
  const name = (document: IdentityDocument | undefined) =>
    document ? `${document.type} from ${document.issuer}` : 'A credential that is no longer in your graph';
  return `${name(left)} and ${name(right)}`;
}

/** The facts two credentials share, as sentences, for a screen reader or a tooltip. */
export function sharedClaimText(claim: SharedClaim): string {
  return `${attributeLabel(claim.attribute)}: ${displayValue(claim.attribute, claim.value, true)}`;
}
