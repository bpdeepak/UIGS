import clsx from 'clsx';
import { attributeLabel, formatDate, isPrivate, type IdentityDocument } from '@/lib/identity';
import { PrivateValue } from '@/components/privacy/Privacy';
import { ROSETTES, WAVES } from './security-print';

interface CredentialDocumentProps {
  document: IdentityDocument;
  /** Claim to mark in red, for conflicts. */
  disputedClaimId?: string;
  /** Claims beyond this are counted, not listed. */
  maxClaims?: number;
  className?: string;
}

export function CredentialDocument({ document, disputedClaimId, maxClaims, className }: CredentialDocumentProps) {
  const { ink, claims } = document;
  const shown = visibleClaims(document, disputedClaimId, maxClaims);
  const hidden = claims.length - shown.length;
  const pattern = ROSETTES[document.type.length % ROSETTES.length];

  return (
    <article
      className={clsx(
        'flex flex-col overflow-hidden rounded-xl bg-paper shadow-sheet ring-1 ring-line',
        className,
      )}
      aria-label={`${document.type} from ${document.issuer}`}
    >
      <header className="relative overflow-hidden px-5 pt-4 pb-5 text-on-ink" style={{ backgroundColor: ink }}>
        <svg
          aria-hidden
          viewBox="0 0 200 200"
          className="absolute -top-14 -right-16 size-52 opacity-30"
          fill="none"
          stroke="currentColor"
          strokeWidth="0.6"
        >
          <path d={pattern} />
        </svg>
        <p className="relative truncate pr-12 text-[13px] leading-5 opacity-85">{document.issuer}</p>
        <h3 className="relative truncate text-xl leading-7 font-medium">{document.type}</h3>
      </header>

      <div className="relative flex flex-1 flex-col px-5 pt-4 pb-4">
        <svg
          aria-hidden
          viewBox="0 0 400 80"
          preserveAspectRatio="none"
          className="absolute inset-x-0 bottom-0 h-28 w-full opacity-15"
          fill="none"
          stroke={ink}
          strokeWidth="0.7"
        >
          <path d={WAVES} vectorEffect="non-scaling-stroke" />
        </svg>
        <dl className="relative space-y-3">
          {shown.map((claim) => {
            const disputed = claim.id === disputedClaimId;
            return (
              <div
                key={claim.id}
                data-disputed={disputed || undefined}
                className={clsx(disputed && '-mx-2 rounded-md bg-stamp-wash px-2 py-1 ring-1 ring-stamp/40')}
              >
                <dt className={clsx('text-xs leading-4', disputed ? 'text-stamp' : 'text-ink-3')}>
                  {attributeLabel(claim.attribute)}
                </dt>
                <dd className="truncate text-sm leading-5 font-medium" title={isPrivate(claim.attribute) ? undefined : claim.value}>
                  <PrivateValue attribute={claim.attribute} value={claim.value} />
                </dd>
              </div>
            );
          })}
        </dl>
        {hidden > 0 && <p className="relative mt-3 text-xs leading-4 text-ink-3">{hidden} more claims</p>}
        <p className="relative mt-auto flex flex-wrap items-center gap-x-4 gap-y-1 pt-4 text-xs leading-4 text-ink-2">
          {document.issuedAt && <span>Issued {formatDate(document.issuedAt)}</span>}
          {document.expiresAt &&
            (document.expired ? (
              <span className="rounded-sm px-1.5 py-0.5 font-medium text-ink ring-1 ring-ink/50">
                Expired {formatDate(document.expiresAt)}
              </span>
            ) : (
              <span>Expires {formatDate(document.expiresAt)}</span>
            ))}
        </p>
      </div>

      <MachineReadableLine document={document} />
    </article>
  );
}

function visibleClaims(document: IdentityDocument, disputedClaimId?: string, max?: number) {
  const { claims } = document;
  if (max === undefined || claims.length <= max) return claims;
  const first = claims.slice(0, max);
  const disputed = claims.find((c) => c.id === disputedClaimId);
  return disputed && !first.includes(disputed) ? [...first.slice(0, -1), disputed] : first;
}

const MRZ_WIDTH = 60;

/** The two `<<<` lines at the foot of a passport page, built from the credential itself. */
function MachineReadableLine({ document }: { document: IdentityDocument }) {
  const encode = (value: string) => value.toUpperCase().replace(/[^A-Z0-9]+/g, '<');
  const day = (iso?: string) => (iso ? iso.slice(2, 10).replace(/-/g, '') : '<<<<<<');
  const name = document.claims.find((c) => c.attribute === 'name')?.value ?? '';
  const lines = [
    `VC<${encode(document.type)}<<${encode(document.issuer)}`,
    `${day(document.issuedAt)}<${day(document.expiresAt)}<${encode(name)}`,
  ];
  return (
    <div
      aria-hidden
      className="border-t border-line bg-surface px-5 py-2.5 font-mono text-[11px] leading-4 tracking-wider text-ink-3 select-none"
    >
      {lines.map((line, i) => (
        // break-all with one visible line cuts between characters, never through one
        <p key={i} className="h-4 overflow-hidden break-all">
          {line.padEnd(MRZ_WIDTH, '<').slice(0, MRZ_WIDTH)}
        </p>
      ))}
    </div>
  );
}
