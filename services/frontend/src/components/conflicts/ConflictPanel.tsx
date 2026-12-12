'use client';

import { useId } from 'react';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { ConflictThread } from '@/components/document/ConflictThread';
import { buttonClass } from '@/components/ui/button';
import { attributeLabel, findClaim, formatDate, formatValue, isPrivate, type Dispute, type IdentityDocument } from '@/lib/identity';
import { PrivateValue, usePrivacy } from '@/components/privacy/Privacy';

interface ConflictPanelProps {
  dispute: Dispute;
  documents: IdentityDocument[];
  onKeep: (side: number) => void;
  disabled?: boolean;
}

/** Both documents side by side, with the disputed claim marked on each. */
export function ConflictPanel({ dispute, documents, onKeep, disabled }: ConflictPanelProps) {
  const headingId = useId();
  const { revealed } = usePrivacy();
  const sides = dispute.sides.map(({ value, choices }) => {
    const claimIds = [...new Set(choices.map((c) => c.claimId))];
    const backers = claimIds.flatMap((id) => findClaim(documents, id)?.document ?? []);
    return { value, claimId: claimIds[0], document: backers[0], others: backers.slice(1) };
  });
  const newest = newerSide(sides.map((s) => s.document));

  return (
    <section aria-labelledby={headingId} className="enter">
      <h2 id={headingId} className="text-lg leading-6 font-medium">
        {attributeLabel(dispute.attribute)}
      </h2>
      <p className="mt-1 text-sm leading-5 text-ink-2">
        {sides.every((s) => s.document)
          ? `${sides[0].document?.issuer} and ${sides[1].document?.issuer} state different values`
          : 'Two credentials state different values'}
      </p>

      <ConflictThread className="mt-5">
        <div className="grid max-w-4xl gap-x-12 max-sm:gap-y-6 sm:grid-cols-2 lg:gap-x-20">
          {sides.map((side, i) => (
            <div key={side.claimId} className="row-span-3 grid min-w-0 grid-rows-subgrid max-sm:gap-y-0">
              {side.document ? (
                <CredentialDocument
                  document={side.document}
                  disputedClaimId={side.claimId}
                  maxClaims={4}
                />
              ) : (
                <p className="rounded-xl bg-surface p-5 font-medium break-words ring-1 ring-line">
                  <PrivateValue attribute={dispute.attribute} value={side.value} />
                </p>
              )}
              <button
                onClick={() => onKeep(i)}
                disabled={disabled}
                className={buttonClass('secondary', 'md', 'mt-4 w-full min-w-0')}
              >
                <span className="truncate">
                  {isPrivate(dispute.attribute) && !revealed ? 'Keep this value' : `Keep ${formatValue(side.value)}`}
                </span>
              </button>
              <div className="mt-2 space-y-1 text-center text-xs leading-4 text-ink-3">
                {side.others.length > 0 && <p>Also stated by {side.others.map((d) => d.issuer).join(', ')}</p>}
                {newest === i && <p>More recent, issued {formatDate(side.document?.issuedAt)}</p>}
              </div>
            </div>
          ))}
        </div>
      </ConflictThread>
    </section>
  );
}

function newerSide([a, b]: (IdentityDocument | undefined)[]): number | undefined {
  if (!a?.issuedAt || !b?.issuedAt) return undefined;
  const difference = new Date(a.issuedAt).getTime() - new Date(b.issuedAt).getTime();
  if (!difference) return undefined;
  return difference > 0 ? 0 : 1;
}
