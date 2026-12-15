import Link from 'next/link';
import clsx from 'clsx';
import { PrivateValue } from '@/components/privacy/Privacy';
import { attributeLabel, type Fact, type IdentityDocument } from '@/lib/identity';

const STATE_LABEL = {
  agreed: null,
  disputed: 'Disputed',
  settled: 'Settled',
  differs: 'Several values',
} as const;

interface FactTableProps {
  facts: Fact[];
  /** Off on the landing page, where there is no conflict to open. */
  linkDisputes?: boolean;
}

/** Every fact once, with each value it has and the documents that state it. */
export function FactTable({ facts, linkDisputes = true }: FactTableProps) {
  return (
    <table className="w-full table-fixed text-left text-sm leading-5">
      <thead>
        <tr className="border-b border-line text-xs leading-4 text-ink-3 max-sm:sr-only">
          <th scope="col" className="w-[28%] py-2.5 pr-4 pl-5 font-normal">
            Fact
          </th>
          <th scope="col" className="py-2.5 pr-4 font-normal">
            Value
          </th>
          <th scope="col" className="w-[36%] py-2.5 pr-5 font-normal">
            Stated by
          </th>
        </tr>
      </thead>
      {facts.map((fact) => (
        <tbody key={fact.attribute} className="border-b border-line last:border-0">
          {fact.values.map((value, i) => (
            <tr key={value.value} className="align-top max-sm:grid max-sm:grid-cols-1 max-sm:px-5 max-sm:py-2">
              {i === 0 ? (
                <th
                  scope="rowgroup"
                  rowSpan={fact.values.length}
                  className="py-2.5 pr-4 pl-5 font-normal text-ink-2 max-sm:p-0 max-sm:text-xs max-sm:leading-4"
                >
                  {attributeLabel(fact.attribute)}
                  <StateNote state={fact.state} link={linkDisputes} />
                </th>
              ) : null}
              <td
                className={clsx(
                  'pr-4 font-medium break-words max-sm:p-0',
                  i === 0 ? 'pt-2.5' : 'pt-0.5',
                  i === fact.values.length - 1 ? 'pb-2.5' : 'pb-0.5',
                  fact.state === 'disputed' && 'text-stamp',
                  fact.state === 'settled' && !value.kept && 'text-ink-3',
                )}
              >
                <PrivateValue attribute={fact.attribute} value={value.value} />
                {value.kept && <span className="ml-2 text-xs font-normal text-accent-ink">Kept</span>}
              </td>
              <td
                className={clsx(
                  'pr-5 max-sm:p-0',
                  i === 0 ? 'pt-2.5' : 'pt-0.5',
                  i === fact.values.length - 1 ? 'pb-2.5' : 'pb-0.5',
                )}
              >
                <ul className="space-y-1">
                  {bySource(value.documents).map(({ document, count }) => (
                    <Source key={document.id} document={document} count={count} />
                  ))}
                </ul>
              </td>
            </tr>
          ))}
        </tbody>
      ))}
    </table>
  );
}

function StateNote({ state, link }: { state: Fact['state']; link: boolean }) {
  const label = STATE_LABEL[state];
  if (!label) return null;
  const className = clsx('block text-xs leading-4 max-sm:ml-2 max-sm:inline', state === 'disputed' ? 'text-stamp' : 'text-ink-3');
  return state === 'disputed' && link ? (
    <Link href="/dashboard/conflicts" className={clsx(className, 'underline underline-offset-2')}>
      {label}
    </Link>
  ) : (
    <span className={className}>{label}</span>
  );
}

/** One line per issuer, however many of its credentials say the same thing. */
function bySource(documents: IdentityDocument[]) {
  const sources = new Map<string, { document: IdentityDocument; count: number }>();
  for (const document of documents) {
    const key = `${document.issuerId || document.issuer}|${document.expired}`;
    const source = sources.get(key);
    if (source) source.count += 1;
    else sources.set(key, { document, count: 1 });
  }
  return [...sources.values()];
}

function Source({ document, count }: { document: IdentityDocument; count: number }) {
  return (
    <li className="flex items-start gap-2 text-ink-2">
      <span aria-hidden className="mt-1 h-3 w-2 shrink-0 rounded-[2px]" style={{ backgroundColor: document.ink }} />
      <span className="min-w-0">
        {document.issuer}
        {count > 1 && <span className="text-ink-3"> ({count} credentials)</span>}
        {document.expired && <span className="text-ink-3"> (expired)</span>}
      </span>
    </li>
  );
}
