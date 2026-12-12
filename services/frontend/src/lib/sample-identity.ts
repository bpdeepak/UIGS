import type { Conflict, IdentityGraph } from '@/types/graph';
import { toDocuments, toFacts } from './identity';

// The landing page renders real components over the demo account's credentials (data/samples).
const USER = 'sample-user';

const CREDENTIALS = [
  {
    id: 's1-university',
    type: 'UniversityDegreeCredential',
    issuer: 'Example University',
    issued: '2024-01-15T00:00:00Z',
    expires: '',
    status: 'active',
    claims: {
      name: 'John Doe',
      dateOfBirth: '1995-06-15',
      email: 'john.doe@example.com',
      'degree.name': 'Bachelor of Science in Computer Science',
      graduationDate: '2024-05-20',
    },
  },
  {
    id: 's2-government',
    type: 'GovernmentIDCredential',
    issuer: 'Example Government Authority',
    issued: '2023-06-01T00:00:00Z',
    expires: '2033-06-01T00:00:00Z',
    status: 'active',
    claims: {
      name: 'John Doe',
      dateOfBirth: '1995-06-15',
      nationality: 'Example Country',
      documentNumber: 'GOV-123456789',
    },
  },
  {
    id: 's3-employment',
    type: 'EmploymentCredential',
    issuer: 'Example Tech Corp',
    issued: '2024-02-01T00:00:00Z',
    expires: '',
    status: 'active',
    claims: {
      name: 'John Doe',
      email: 'john.doe@exampletech.com',
      position: 'Senior Software Engineer',
      department: 'Engineering',
      startDate: '2024-02-01',
    },
  },
];

const claimId = (credential: string, attribute: string) => `${credential}/${attribute}`;

const graph: IdentityGraph = {
  nodes: CREDENTIALS.flatMap((c) => [
    {
      nodeId: c.id,
      nodeType: 'Credential' as const,
      properties: {
        credential_type: c.type,
        issuer_name: c.issuer,
        issuance_date: c.issued,
        expiration_date: c.expires,
        status: c.status,
      },
    },
    ...Object.entries(c.claims).map(([attribute, value]) => ({
      nodeId: claimId(c.id, attribute),
      nodeType: 'Claim' as const,
      properties: { attribute, value },
    })),
  ]),
  edges: CREDENTIALS.flatMap((c) => [
    { edgeId: `${c.id}-user`, edgeType: 'BELONGS_TO' as const, sourceId: c.id, targetId: USER, confidence: 1 },
    ...Object.keys(c.claims).map((attribute) => ({
      edgeId: `${c.id}-${attribute}`,
      edgeType: 'SUPPORTS' as const,
      sourceId: c.id,
      targetId: claimId(c.id, attribute),
      confidence: 1,
    })),
  ]),
  nodeCount: 0,
  edgeCount: 0,
};

const conflict: Conflict = {
  conflictId: 'sample',
  attribute: 'email',
  claimAId: claimId('s1-university', 'email'),
  claimAValue: 'john.doe@example.com',
  claimBId: claimId('s3-employment', 'email'),
  claimBValue: 'john.doe@exampletech.com',
};

export const sampleDocuments = toDocuments(graph);
export const sampleFacts = toFacts(sampleDocuments, [conflict], graph);
export const [sampleUniversity, sampleGovernment, sampleEmployment] = sampleDocuments;
