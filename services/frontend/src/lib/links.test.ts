import { describe, expect, it } from 'vitest';
import { pairLabel, reasons, scoreLabel, scorePercent, sharedClaims } from './links';
import { toDocuments } from './identity';
import { graphOf } from '@/test/utils';
import type { LinkSuggestion } from '@/types/graph';

const documents = toDocuments(
  graphOf([
    {
      id: 'job',
      type: 'EmploymentCredential',
      issuer: 'Acme Corp',
      claims: [
        ['j-name', 'name', 'John Doe'],
        ['j-email', 'email', 'john@acme.com'],
        ['j-dob', 'dateOfBirth', '1995-06-15'],
      ],
    },
    {
      id: 'uni',
      type: 'UniversityDegreeCredential',
      issuer: 'Example University',
      claims: [
        ['u-name', 'name', 'John Doe'],
        ['u-email', 'email', 'john@uni.edu'],
        ['u-dob', 'dateOfBirth', '1995-06-15'],
      ],
    },
  ]),
);

const suggestion: LinkSuggestion = {
  pairId: 'job|uni',
  sourceId: 'job',
  targetId: 'uni',
  score: 0.93,
  contributions: [
    { feature: 'email_match', value: 0, weight: -0.12 },
    { feature: 'name_similarity', value: 1, weight: 0.41 },
    { feature: 'dob_match', value: 1, weight: 0.35 },
    { feature: 'attribute_overlap', value: 0.5, weight: 0 },
  ],
};

describe('sharedClaims', () => {
  it('lists the facts both credentials state the same way', () => {
    const shared = sharedClaims(documents[0], documents[1]);
    expect(shared.map((claim) => claim.attribute)).toEqual(['name', 'dateOfBirth']);
  });

  it('treats a date written differently as the same value', () => {
    const left = { ...documents[0], claims: [{ id: 'a', attribute: 'dateOfBirth', value: '1995-06-15' }] };
    const right = { ...documents[1], claims: [{ id: 'b', attribute: 'date_of_birth', value: '15 June 1995' }] };
    expect(sharedClaims(left, right)).toHaveLength(1);
  });

  it('is empty when one side is missing', () => {
    expect(sharedClaims(documents[0], undefined)).toEqual([]);
  });
});

describe('reasons', () => {
  it('splits the explanation into what counts for and against, strongest first', () => {
    const { supports, against } = reasons(suggestion);
    expect(supports.map((reason) => reason.feature)).toEqual(['name_similarity', 'dob_match']);
    expect(supports[0].sentence).toBe('Exactly the same name');
    expect(supports[0].share).toBe(1);
    expect(against.map((reason) => reason.sentence)).toEqual(['Different email addresses']);
  });

  it('leaves out signals that did not move the score', () => {
    expect(reasons(suggestion).supports.some((reason) => reason.feature === 'attribute_overlap')).toBe(false);
  });

  it('keeps a feature it does not know, under its own name', () => {
    const unknown = reasons({ ...suggestion, contributions: [{ feature: 'device_match', value: 0.8, weight: 0.2 }] });
    expect(unknown.supports[0].label).toBe('Device match');
    expect(unknown.supports[0].sentence).toBe('80%');
  });
});

describe('score helpers', () => {
  it('describes the score without deciding whether to show the pair', () => {
    expect(scoreLabel(0.97)).toBe('Very strong match');
    expect(scoreLabel(0.9)).toBe('Strong match');
    expect(scoreLabel(0.75)).toBe('Likely match');
    // Below the engine's threshold, and still shown: the engine decided to send it.
    expect(scoreLabel(0.42)).toBe('Weak match');
  });

  it('rounds the score to a whole percentage', () => {
    expect(scorePercent(0.934)).toBe(93);
    expect(scorePercent(1.4)).toBe(100);
  });

  it('names a pair by both credentials', () => {
    expect(pairLabel(documents[0], documents[1])).toBe(
      'Employment from Acme Corp and University degree from Example University',
    );
  });

  it('says so when a credential has left the graph', () => {
    expect(pairLabel(undefined, documents[1])).toBe(
      'A credential that is no longer in your graph and University degree from Example University',
    );
  });
});
