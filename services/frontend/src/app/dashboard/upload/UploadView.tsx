'use client';

import { useEffect, useRef, useState } from 'react';
import Link from 'next/link';
import { Check, FileUp } from 'lucide-react';
import clsx from 'clsx';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { Header } from '@/components/layout/Header';
import { buttonClass } from '@/components/ui/button';
import { useGraph } from '@/hooks/useGraph';
import { credentialKey, ingestCredential } from '@/lib/api-client';
import { findSameDocument, previewDocument, type IdentityDocument } from '@/lib/identity';

const MAX_BYTES = 1024 * 1024; // the ingestion service rejects larger bodies

interface Draft {
  fileName: string;
  payload: Record<string, unknown>;
  document: IdentityDocument;
}

export function UploadView() {
  const { documents, refetch } = useGraph();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [added, setAdded] = useState<string[]>([]);
  const [duplicate, setDuplicate] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const refreshTimers = useRef<ReturnType<typeof setTimeout>[]>([]);

  // The graph is refetched a few times after an upload; nothing should fire once
  // the page is gone.
  useEffect(() => () => refreshTimers.current.forEach(clearTimeout), []);

  const open = async (file: File) => {
    setError(null);
    setDraft(null);
    try {
      setDraft(await readCredential(file, documents));
    } catch (err) {
      setError(`${file.name}: ${messageOf(err)}`);
    }
  };

  const alreadyAdded = draft !== null && findSameDocument(documents, draft.document) !== undefined;

  const upload = async () => {
    if (!draft) return;
    setUploading(true);
    setError(null);
    setDuplicate(null);
    try {
      const name = `${draft.document.type} from ${draft.document.issuer}`;
      const response = await ingestCredential(
        { source_type: 'VC', payload: draft.payload },
        await credentialKey(draft.payload),
      );
      if (response.status === 'duplicate') {
        // The graph has not necessarily caught up with the first upload yet, so this
        // is the only place the visitor can be told nothing was added a second time.
        setDuplicate(name);
        setDraft(null);
        return;
      }
      setAdded((list) => [...list, name]);
      setDraft(null);
      // The graph is updated from a queue, shortly after the upload is accepted.
      refreshTimers.current.forEach(clearTimeout);
      refreshTimers.current = [1000, 4000, 10000].map((delay) => setTimeout(refetch, delay));
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setUploading(false);
    }
  };

  return (
    <div className="mx-auto w-full max-w-[1440px] px-5 py-6 md:px-8 md:py-8">
      <Header title="Add credential" description="Check what a credential says before it joins your graph" />

      <div className="mt-8 grid max-w-[1120px] items-start gap-8 lg:grid-cols-[1fr_320px] lg:gap-12">
        <div className="min-w-0">
          {error && (
            <p role="alert" className="mb-4 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 break-words text-stamp">
              {error}
            </p>
          )}
          {draft ? (
            <div className="enter">
              <CredentialDocument document={draft.document} className="max-w-md" />
              <p className="mt-4 text-sm leading-5 text-ink-2">
                Read from <span className="font-mono text-[13px] break-all text-ink">{draft.fileName}</span>
              </p>
              {alreadyAdded && (
                <p role="status" className="mt-2 text-sm leading-5 font-medium">
                  This credential is already in your graph
                </p>
              )}
              <div className="mt-4 flex gap-2">
                {!alreadyAdded && (
                  <button onClick={upload} disabled={uploading} className={buttonClass('primary')}>
                    {uploading ? 'Adding' : 'Add to graph'}
                  </button>
                )}
                <button onClick={() => setDraft(null)} disabled={uploading} className={buttonClass('secondary')}>
                  Choose another file
                </button>
              </div>
            </div>
          ) : (
            <DropZone onFile={open} />
          )}

          {duplicate && (
            <section role="status" className="mt-8">
              <h2 className="text-sm leading-5 font-medium">Already in your graph</h2>
              <p className="mt-2 text-sm leading-5 text-ink-2">
                This credential is already in your graph, so it was not added again: {duplicate}.
              </p>
            </section>
          )}

          {added.length > 0 && (
            <section role="status" className="mt-8">
              <h2 className="text-sm leading-5 font-medium">Added just now</h2>
              <ul className="mt-2 space-y-1">
                {added.map((name, i) => (
                  <li key={i} className="flex items-center gap-2 text-sm leading-5 text-ink-2">
                    <Check aria-hidden size={16} strokeWidth={1.5} className="shrink-0 text-accent-ink" />
                    {name}
                  </li>
                ))}
              </ul>
              <p className="mt-2 text-sm leading-5 text-ink-3">New claims reach your graph within a few seconds</p>
              <Link href="/dashboard" className={buttonClass('secondary', 'md', 'mt-4')}>
                View dashboard
              </Link>
            </section>
          )}
        </div>

        <FormatGuide />
      </div>
    </div>
  );
}

function DropZone({ onFile }: { onFile: (file: File) => void }) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);

  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        const file = e.dataTransfer.files[0];
        if (file) onFile(file);
      }}
      className={clsx(
        'flex min-h-80 flex-col items-center justify-center rounded-xl border border-dashed px-6 py-12 text-center transition-colors duration-150',
        over ? 'border-accent bg-accent-wash' : 'border-ink-3/60 bg-surface',
      )}
    >
      <FileUp aria-hidden size={18} strokeWidth={1.5} className="text-ink-3" />
      <p className="mt-3 text-lg leading-6 font-medium">Drop a credential file here</p>
      <p className="mt-1 text-sm leading-5 text-ink-2">One W3C Verifiable Credential as JSON, up to 1 MB</p>
      <input
        ref={inputRef}
        type="file"
        accept=".json,.jsonld,application/json,application/ld+json"
        className="hidden"
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = ''; // lets the same file be chosen again after a fix
          if (file) onFile(file);
        }}
      />
      <button onClick={() => inputRef.current?.click()} className={buttonClass('primary', 'md', 'mt-5')}>
        Choose file
      </button>
    </div>
  );
}

const FIELDS = [
  ['issuer', 'Who issued it'],
  ['type', 'What kind it is, such as a degree, a job or a government ID'],
  ['issuanceDate', 'When it was issued'],
  ['credentialSubject', 'What it says about you'],
];

function FormatGuide() {
  return (
    <aside aria-labelledby="format" className="lg:border-l lg:border-line lg:pl-8">
      <h2 id="format" className="text-sm leading-5 font-medium">
        What the file needs
      </h2>
      <dl className="mt-4 space-y-4">
        {FIELDS.map(([field, meaning]) => (
          <div key={field}>
            <dt className="font-mono text-[13px] leading-5">{field}</dt>
            <dd className="text-sm leading-5 text-ink-2">{meaning}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-6 border-t border-line pt-4 text-sm leading-5 text-ink-2">
        Signatures are not checked yet. A credential is shown as its file states it.
      </p>
    </aside>
  );
}

async function readCredential(file: File, documents: IdentityDocument[]): Promise<Draft> {
  if (file.size > MAX_BYTES) throw new Error('The file is larger than 1 MB');
  let payload: unknown;
  try {
    payload = JSON.parse(await file.text());
  } catch {
    throw new Error('The file is not valid JSON');
  }
  const document = previewDocument(payload, documents);
  return { fileName: file.name, payload: payload as Record<string, unknown>, document };
}

function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : 'Something went wrong';
}
