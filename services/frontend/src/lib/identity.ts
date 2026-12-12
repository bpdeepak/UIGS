import type { Conflict, GraphNode, IdentityGraph } from '@/types/graph';

export interface DocumentClaim {
  id: string;
  attribute: string;
  value: string;
}

export interface IdentityDocument {
  id: string;
  type: string;
  issuer: string;
  issuerId: string;
  issuedAt?: string;
  expiresAt?: string;
  expired: boolean;
  ink: string;
  claims: DocumentClaim[];
}

export interface FactValue {
  value: string;
  /** The user chose this value when settling a conflict. */
  kept: boolean;
  documents: IdentityDocument[];
}

export interface Fact {
  attribute: string;
  values: FactValue[];
  state: 'agreed' | 'disputed' | 'settled' | 'differs';
}

/** One disagreement to settle: every open conflict between the same two values of a fact. */
export interface Dispute {
  id: string;
  attribute: string;
  sides: [DisputeSide, DisputeSide];
}

export interface DisputeSide {
  value: string;
  /** The claim to keep in each conflict, in the same order on both sides. */
  choices: { conflictId: string; claimId: string }[];
}

// Red stays out of this list: it only ever means a conflict.
const INKS = ['#17573f', '#2f4a6d', '#6d3b57', '#76531b', '#1f5a66', '#4d4a3f', '#4a4380', '#5c5f1e'];

const ISSUER_NAMES: Record<string, string> = { 'https://accounts.google.com': 'Google' };

const text = (value: unknown) => (value === null || value === undefined ? '' : String(value));

/** Turns the flat node and edge lists into documents with their claims. */
export function toDocuments(graph: IdentityGraph | undefined): IdentityDocument[] {
  if (!graph) return [];
  const claims = new Map(graph.nodes.filter((n) => n.nodeType === 'Claim').map((n) => [n.nodeId, n]));
  const claimsOf = new Map<string, DocumentClaim[]>();
  for (const edge of graph.edges) {
    const claim = edge.edgeType === 'SUPPORTS' ? claims.get(edge.targetId) : undefined;
    if (!claim) continue;
    const list = claimsOf.get(edge.sourceId) ?? [];
    list.push({
      id: claim.nodeId,
      attribute: text(claim.properties.attribute),
      value: text(claim.properties.value),
    });
    claimsOf.set(edge.sourceId, list);
  }

  const inks = new Map<string, string>();
  return graph.nodes
    .filter((n) => n.nodeType === 'Credential')
    .sort(byCreation) // new issuers go last, so existing ones keep their ink
    .map((node) => {
      const issuer = text(node.properties.issuer) || text(node.properties.issuer_name);
      if (!inks.has(issuer)) inks.set(issuer, INKS[inks.size % INKS.length]);
      return toDocument(node, claimsOf.get(node.nodeId) ?? [], inks.get(issuer)!);
    });
}

function byCreation(a: GraphNode, b: GraphNode): number {
  const created = (n: GraphNode) => text(n.properties.created_at);
  return created(a).localeCompare(created(b)) || a.nodeId.localeCompare(b.nodeId);
}

function toDocument(node: GraphNode, claims: DocumentClaim[], ink: string): IdentityDocument {
  const p = node.properties;
  return {
    id: node.nodeId,
    type: credentialTitle(text(p.credential_type)),
    issuer: text(p.issuer_name) || ISSUER_NAMES[text(p.issuer)] || text(p.issuer) || 'Unknown issuer',
    issuerId: text(p.issuer),
    issuedAt: text(p.issuance_date) || undefined,
    expiresAt: text(p.expiration_date) || undefined,
    expired: p.status === 'expired',
    ink,
    claims: [...claims].sort(byAttribute),
  };
}

/** Groups claims by attribute, so each fact lists its values and who backs them. */
export function toFacts(
  documents: IdentityDocument[],
  conflicts: Conflict[],
  graph: IdentityGraph | undefined,
): Fact[] {
  const open = new Set(conflicts.flatMap((c) => [c.claimAId, c.claimBId]));
  const kept = new Set<string>();
  const dropped = new Set<string>();
  for (const { preferredClaimId, sourceId, targetId } of graph?.edges ?? []) {
    if (!preferredClaimId) continue;
    kept.add(preferredClaimId);
    dropped.add(preferredClaimId === sourceId ? targetId : sourceId);
  }
  const byName = new Map<string, { claim: DocumentClaim; doc: IdentityDocument }[]>();
  for (const doc of documents) {
    for (const claim of doc.claims) {
      byName.set(claim.attribute, [...(byName.get(claim.attribute) ?? []), { claim, doc }]);
    }
  }

  return [...byName.entries()]
    .map(([attribute, entries]) => {
      const values = new Map<string, FactValue>();
      for (const { claim, doc } of entries) {
        const key = normalizeValue(claim.value);
        const existing = values.get(key) ?? { value: claim.value, kept: false, documents: [] };
        existing.documents.push(doc);
        if (kept.has(claim.id) && !dropped.has(claim.id)) existing.kept = true;
        values.set(key, existing);
      }
      const ids = entries.map((e) => e.claim.id);
      let state: Fact['state'] = 'agreed';
      if (ids.some((id) => open.has(id))) state = 'disputed';
      else if (ids.some((id) => kept.has(id))) state = 'settled';
      else if (values.size > 1) state = 'differs';
      return { attribute, values: [...values.values()], state };
    })
    .sort(byAttribute);
}

export function toDisputes(conflicts: Conflict[]): Dispute[] {
  const disputes = new Map<string, Dispute>();
  for (const c of conflicts) {
    const a = { key: normalizeValue(c.claimAValue), value: c.claimAValue, claimId: c.claimAId };
    const b = { key: normalizeValue(c.claimBValue), value: c.claimBValue, claimId: c.claimBId };
    const [first, second] = a.key < b.key ? [a, b] : [b, a];
    const id = JSON.stringify([c.attribute, first.key, second.key]);
    const dispute = disputes.get(id) ?? {
      id,
      attribute: c.attribute,
      sides: [
        { value: first.value, choices: [] },
        { value: second.value, choices: [] },
      ],
    };
    dispute.sides[0].choices.push({ conflictId: c.conflictId, claimId: first.claimId });
    dispute.sides[1].choices.push({ conflictId: c.conflictId, claimId: second.claimId });
    disputes.set(id, dispute);
  }
  return [...disputes.values()];
}

/** A document already in the graph with the same content, as the graph engine would see it. */
export function findSameDocument(documents: IdentityDocument[], candidate: IdentityDocument) {
  const content = (d: IdentityDocument) =>
    JSON.stringify([
      d.type,
      d.issuerId,
      d.issuer,
      d.issuedAt ?? '',
      d.expiresAt ?? '',
      d.claims.map((c) => [c.attribute, c.value]),
    ]);
  const wanted = content(candidate);
  return documents.find((d) => content(d) === wanted);
}

/** The document and claim behind one side of a conflict. */
export function findClaim(documents: IdentityDocument[], claimId: string) {
  for (const document of documents) {
    const claim = document.claims.find((c) => c.id === claimId);
    if (claim) return { document, claim };
  }
  return undefined;
}

const PRIORITY = ['name', 'dateOfBirth', 'email', 'nationality', 'documentNumber'];

function byAttribute(a: { attribute: string }, b: { attribute: string }): number {
  const order = (name: string) => (PRIORITY.includes(name) ? PRIORITY.indexOf(name) : PRIORITY.length);
  return order(a.attribute) - order(b.attribute) || a.attribute.localeCompare(b.attribute);
}

function words(name: string): string {
  return name
    .replace(/_/g, ' ')
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2')
    .trim();
}

function sentence(value: string): string {
  const lowered = value
    .split(/\s+/)
    .map((w) => (/^[A-Z]{2,}$/.test(w) ? w : w.toLowerCase()))
    .join(' ');
  return lowered.charAt(0).toUpperCase() + lowered.slice(1);
}

/** `dateOfBirth` -> `Date of birth`, `degree.name` -> `Degree name`. */
export function attributeLabel(attribute: string): string {
  return sentence(words(attribute.replace(/\./g, ' '))).replace(/\bid\b/g, 'ID');
}

/** `UniversityDegreeCredential` -> `University degree`. */
export function credentialTitle(type: string): string {
  if (type === 'OIDCCredential') return 'Sign-in account';
  const name = type.replace(/Credential$/, '');
  return name && name !== 'Verifiable' ? sentence(words(name)) : 'Credential';
}

const dateFormat = new Intl.DateTimeFormat('en-GB', {
  day: 'numeric',
  month: 'short',
  year: 'numeric',
  timeZone: 'UTC',
});

export function formatDate(iso: string | undefined): string {
  if (!iso) return '';
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? iso : dateFormat.format(date);
}

// Facts that identify or locate a person; hidden until the user asks to see them.
const PRIVATE = new Set([
  'dateofbirth', 'birthdate', 'dob', 'placeofbirth', 'birthplace',
  'documentnumber', 'idnumber', 'passportnumber', 'nationalid', 'nationalidnumber', 'ssn',
  'socialsecuritynumber', 'taxid', 'licensenumber', 'employeeid', 'studentid', 'memberid',
  'address', 'streetaddress', 'homeaddress', 'postalcode', 'zipcode', 'phone', 'phonenumber', 'telephone', 'mobile',
]);

/** Whether a value of this attribute is hidden by default. Nested facts count by any part: address.street is private. */
export function isPrivate(attribute: string): boolean {
  return attribute.split('.').some((part) => PRIVATE.has(part.toLowerCase().replace(/[\s_-]/g, '')));
}

/** Same length for every value, so the mask says nothing about what it hides. */
export const MASK = '••••••';

/** A value as text, masked if it is private and not revealed. */
export function displayValue(attribute: string, value: string, revealed: boolean): string {
  return revealed || !isPrivate(attribute) ? formatValue(value) : MASK;
}

export function formatValue(value: string): string {
  const day = isoDay(value);
  if (day) return formatDate(day);
  if (value === 'true') return 'Yes';
  if (value === 'false') return 'No';
  return listItems(value)?.join(', ') ?? value;
}

/** Lists are stored as JSON text; undefined for anything that is not a list of plain values. */
function listItems(value: string): string[] | undefined {
  if (!value.startsWith('[')) return undefined;
  try {
    const items: unknown = JSON.parse(value);
    if (Array.isArray(items) && items.every((i) => typeof i !== 'object')) return items.map(String);
  } catch {
    // Not JSON after all: show the text as it is.
  }
  return undefined;
}

const MONTHS = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec'];
const FULL_MONTHS =
  'january february march april may june july august september october november december'.split(' ');

/** The date formats NormalizeValue in the graph engine understands, as YYYY-MM-DD. */
function isoDay(value: string): string | undefined {
  const v = value.trim().replace(/\s+/g, ' ');
  const numeric = /^(\d{4})-(\d\d)-(\d\d)(?:T\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d))?$/.exec(v) ?? /^(\d{4})\/(\d\d)\/(\d\d)$/.exec(v);
  if (numeric) return validDay(numeric[1], numeric[2], numeric[3]);
  const monthFirst = /^([a-z]+) (\d{1,2}), (\d{4})$/i.exec(v);
  if (monthFirst) return validDay(monthFirst[3], monthNumber(monthFirst[1], true), monthFirst[2]);
  const dayFirst = /^(\d{1,2}) ([a-z]+) (\d{4})$/i.exec(v);
  if (dayFirst) return validDay(dayFirst[3], monthNumber(dayFirst[2], false), dayFirst[1]);
  return undefined;
}

function monthNumber(name: string, allowShort: boolean): string {
  const lower = name.toLowerCase();
  const full = FULL_MONTHS.indexOf(lower);
  return String((full >= 0 || !allowShort ? full : MONTHS.indexOf(lower)) + 1);
}

function validDay(year: string, month: string, day: string): string | undefined {
  const iso = `${year}-${month.padStart(2, '0')}-${day.padStart(2, '0')}`;
  const date = new Date(`${iso}T00:00:00Z`);
  // Date rolls 31 Feb over to March, so check that it came back unchanged.
  return !Number.isNaN(date.getTime()) && date.toISOString().startsWith(iso) ? iso : undefined;
}

/** Must agree with NormalizeValue in the graph engine, or the table shows differences it does not report. */
export function normalizeValue(value: string): string {
  return isoDay(value) ?? value.trim().replace(/\s+/g, ' ').toLowerCase();
}

const CREDENTIAL_DATE = /^\d{4}-\d\d-\d\d(T\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)?)?$/;

/** A bare date is valid through that whole day, and times without a zone are UTC, as in the graph engine. */
function expiryTime(value: string): number {
  if (value.length === 10) return new Date(`${value}T00:00:00Z`).getTime() + 24 * 60 * 60 * 1000;
  return new Date(/(Z|[+-]\d\d:\d\d)$/.test(value) ? value : `${value}Z`).getTime();
}

/** The issuer's ink if it is already in the graph, otherwise the one it will get. */
function inkFor(issuer: string, documents: IdentityDocument[]): string {
  const known = documents.find((d) => (d.issuerId || d.issuer) === issuer);
  const issuers = new Set(documents.map((d) => d.issuerId || d.issuer));
  return known?.ink ?? INKS[issuers.size % INKS.length];
}

/** Reads a credential file the way the graph engine will, so it can be previewed before upload. */
export function previewDocument(payload: unknown, documents: IdentityDocument[]): IdentityDocument {
  if (!isObject(payload)) throw new Error('The file must contain one JSON object');
  const missing = ['@context', 'type', 'issuer', 'issuanceDate', 'credentialSubject'].filter((k) => !payload[k]);
  if (missing.length > 0) throw new Error(`This credential is missing ${missing.join(', ')}`);
  const subject = payload.credentialSubject;
  if (!isObject(subject)) throw new Error('credentialSubject must be an object');

  const claims = flatten(subject).sort(byAttribute);
  if (claims.length === 0) throw new Error('credentialSubject does not say anything about you');
  for (const field of ['issuanceDate', 'expirationDate']) {
    const value = payload[field];
    if (value && !CREDENTIAL_DATE.test(text(value).trim())) {
      throw new Error(`${field} must be a date such as 2024-01-31`);
    }
  }

  const types = Array.isArray(payload.type) ? payload.type.map(String) : [String(payload.type)];
  const issuer = payload.issuer;
  const issuerId = isObject(issuer) ? text(issuer.id) : text(issuer);
  const issuerName = (isObject(issuer) && text(issuer.name)) || issuerId;
  if (!issuerName.trim()) throw new Error('issuer needs an id or a name');
  const expiresAt = text(payload.expirationDate) || undefined;
  return {
    id: 'preview',
    type: credentialTitle(types.find((t) => t !== 'VerifiableCredential') ?? ''),
    issuer: issuerName,
    issuerId,
    issuedAt: text(payload.issuanceDate),
    expiresAt,
    expired: expiresAt !== undefined && expiryTime(expiresAt) <= Date.now(),
    ink: inkFor(issuerId || issuerName, documents),
    claims,
  };
}

function flatten(subject: Record<string, unknown>, prefix = ''): DocumentClaim[] {
  return Object.entries(subject).flatMap(([key, value]) => {
    const attribute = prefix ? `${prefix}.${key}` : key;
    if (attribute === 'id' || isEmpty(value)) return [];
    if (isObject(value)) return flatten(value, attribute);
    return [{ id: attribute, attribute, value: Array.isArray(value) ? JSON.stringify(value) : String(value) }];
  });
}

function isEmpty(value: unknown): boolean {
  if (Array.isArray(value)) return value.length === 0;
  return value === null || value === undefined || (typeof value === 'string' && value.trim() === '');
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
