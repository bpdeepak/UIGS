'use client';

import Link from 'next/link';
import { X } from 'lucide-react';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { buttonClass } from '@/components/ui/button';
import { PrivateValue } from '@/components/privacy/Privacy';
import { attributeLabel, findClaim, normalizeValue, type Fact, type IdentityDocument } from '@/lib/identity';
import type { GraphNode } from '@/types/graph';

interface NodeDetailsProps {
  node: GraphNode;
  documents: IdentityDocument[];
  facts: Fact[];
  onClose: () => void;
}

export function NodeDetails({ node, documents, facts, onClose }: NodeDetailsProps) {
  const document = documents.find((d) => d.id === node.nodeId);
  const found = findClaim(documents, node.nodeId);

  return (
    <section aria-label="Selected item" className="enter min-h-0 overflow-y-auto rounded-xl bg-surface p-4 shadow-sheet ring-1 ring-line">
      <div className="mb-3 flex items-center justify-between">
        <h2 className="text-sm font-medium">{document ? 'Credential' : found ? 'Claim' : 'You'}</h2>
        <button
          onClick={onClose}
          aria-label="Close details"
          className="-mr-1 grid size-8 place-items-center rounded-lg text-ink-3 transition-colors duration-150 hover:bg-raised hover:text-ink"
        >
          <X size={16} strokeWidth={1.5} />
        </button>
      </div>

      {document && <CredentialDocument document={document} className="rounded-lg shadow-none" />}
      {found && (
        <ClaimDetails
          attribute={found.claim.attribute}
          value={found.claim.value}
          document={found.document}
          fact={facts.find((f) => f.attribute === found.claim.attribute)}
        />
      )}
      {!document && !found && (
        <p className="text-sm leading-5 text-ink-2">
          {documents.length} credentials describe you, with {facts.length} different facts between them.
        </p>
      )}

      <details className="mt-4 border-t border-line pt-3 text-xs leading-4 text-ink-3">
        <summary className="cursor-pointer rounded-sm">Technical details</summary>
        <dl className="mt-3 space-y-2">
          {Object.entries({ node_id: node.nodeId, ...node.properties })
            .filter(([, value]) => value !== '' && value !== null)
            .map(([key, value]) => (
              <div key={key}>
                <dt>{attributeLabel(key)}</dt>
                <dd className="font-mono break-all text-ink-2">
                  {typeof value === 'object' ? JSON.stringify(value) : String(value)}
                </dd>
              </div>
            ))}
        </dl>
      </details>
    </section>
  );
}

interface ClaimDetailsProps {
  attribute: string;
  value: string;
  document: IdentityDocument;
  fact: Fact | undefined;
}

function ClaimDetails({ attribute, value, document, fact }: ClaimDetailsProps) {
  const same = (v: string) => normalizeValue(v) === normalizeValue(value);
  const agreeing = fact?.values.find((v) => same(v.value))?.documents.filter((d) => d.id !== document.id) ?? [];
  const others = fact?.values.filter((v) => !same(v.value)) ?? [];

  return (
    <div className="space-y-4 text-sm leading-5">
      <div>
        <p className="text-xs leading-4 text-ink-3">{attributeLabel(attribute)}</p>
        <p className="mt-1 text-lg leading-6 font-medium break-words">
          <PrivateValue attribute={attribute} value={value} />
        </p>
      </div>
      <div>
        <p className="text-xs leading-4 text-ink-3">Stated by</p>
        <p className="mt-1">
          {document.issuer}
          {document.expired && <span className="text-ink-3"> (expired)</span>}
        </p>
        {agreeing.map((d) => (
          <p key={d.id}>{d.issuer}</p>
        ))}
      </div>
      {others.length > 0 && (
        <div>
          <p className="text-xs leading-4 text-ink-3">Other values</p>
          {others.map((o) => (
            <p key={o.value} className="mt-1 break-words">
              <PrivateValue attribute={attribute} value={o.value} />
              <span className="block text-xs leading-4 text-ink-3">{o.documents.map((d) => d.issuer).join(', ')}</span>
            </p>
          ))}
        </div>
      )}
      {fact?.state === 'disputed' && (
        <Link href="/dashboard/conflicts" className={buttonClass('secondary', 'sm', 'w-full')}>
          Review conflict
        </Link>
      )}
    </div>
  );
}
