import { describe, expect, it } from 'vitest';
import {
  displayValue,
  formatValue,
  isPrivate,
  MASK,
  normalizeValue,
  previewDocument,
  toDisputes,
} from './identity';
import { safeReturnPath } from './return-path';

const credential = (overrides: Record<string, unknown> = {}) => ({
  '@context': ['https://www.w3.org/2018/credentials/v1'],
  type: ['VerifiableCredential', 'UniversityDegreeCredential'],
  issuer: { id: 'did:example:uni', name: 'Example University' },
  issuanceDate: '2024-01-15T00:00:00Z',
  credentialSubject: { name: 'John Doe', degree: { name: 'BSc' } },
  ...overrides,
});

describe('previewDocument', () => {
  it('reads a credential the way the graph engine will', () => {
    const doc = previewDocument(credential(), []);
    expect(doc.type).toBe('University degree');
    expect(doc.issuer).toBe('Example University');
    expect(doc.claims.map((c) => [c.attribute, c.value])).toEqual([
      ['name', 'John Doe'],
      ['degree.name', 'BSc'],
    ]);
  });

  it('accepts a single type string', () => {
    expect(previewDocument(credential({ type: 'VerifiableCredential' }), []).type).toBe('Credential');
  });

  it.each([
    ['missing fields', credential({ issuer: undefined }), /missing issuer/],
    ['no claims', credential({ credentialSubject: {} }), /does not say anything about you/],
    ['a date that is not a date', credential({ issuanceDate: 'yesterday' }), /must be a date/],
    ['not an object', [credential()], /one JSON object/],
  ])('rejects %s', (_, payload, message) => {
    expect(() => previewDocument(payload, [])).toThrow(message);
  });
});

describe('normalizeValue', () => {
  it('treats spelling and date format differences as the same value', () => {
    expect(normalizeValue('John Doe')).toBe(normalizeValue('  JOHN   doe '));
    expect(normalizeValue('January 1, 1990')).toBe(normalizeValue('1990-01-01T00:00:00Z'));
  });

  it('keeps different values apart', () => {
    expect(normalizeValue('1990-01-01')).not.toBe(normalizeValue('1990-01-02'));
  });
});

describe('formatValue', () => {
  it.each([
    ['1995-06-15', '15 Jun 1995'],
    ['true', 'Yes'],
    ['["Go","Rust"]', 'Go, Rust'],
    ['[not json', '[not json'],
  ])('shows %s as %s', (value, shown) => {
    expect(formatValue(value)).toBe(shown);
  });
});

describe('private values', () => {
  it.each([
    ['dateOfBirth', true],
    ['date_of_birth', true],
    ['address.street', true],
    ['employeeId', true],
    ['name', false],
    ['email', false],
    ['degree.name', false],
  ])('%s is private: %s', (attribute, expected) => {
    expect(isPrivate(attribute)).toBe(expected);
  });

  it('masks private values until revealed', () => {
    expect(displayValue('dateOfBirth', '1995-06-15', false)).toBe(MASK);
    expect(displayValue('dateOfBirth', '1995-06-15', true)).toBe('15 Jun 1995');
    expect(displayValue('name', 'John Doe', false)).toBe('John Doe');
  });
});

describe('toDisputes', () => {
  it('groups conflicts over the same two values into one decision', () => {
    const disputes = toDisputes([
      { conflictId: 'c1', attribute: 'email', claimAId: 'a1', claimAValue: 'a@x.com', claimBId: 'b1', claimBValue: 'b@x.com' },
      { conflictId: 'c2', attribute: 'email', claimAId: 'b2', claimAValue: 'B@X.com', claimBId: 'a2', claimBValue: 'a@x.com' },
    ]);
    expect(disputes).toHaveLength(1);
    expect(disputes[0].sides.map((s) => s.choices.map((c) => c.claimId))).toEqual([
      ['a1', 'a2'],
      ['b1', 'b2'],
    ]);
  });
});

describe('safeReturnPath', () => {
  it.each([
    ['/dashboard/conflicts', '/dashboard/conflicts'],
    ['/dashboard', '/dashboard'],
    ['https://evil.example', '/dashboard'],
    ['//evil.example', '/dashboard'],
    ['/dashboard/../login', '/dashboard'],
    [undefined, '/dashboard'],
  ])('%s goes to %s', (next, expected) => {
    expect(safeReturnPath(next)).toBe(expected);
  });
});
