import Link from 'next/link';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { ConflictThread } from '@/components/document/ConflictThread';
import { FactTable } from '@/components/profile/FactTable';
import { TryDemoButton } from '@/components/session/TryDemoButton';
import { ThemeToggle } from '@/components/theme/ThemeToggle';
import { Logo } from '@/components/ui/Logo';
import { buttonClass } from '@/components/ui/button';
import { formatDate } from '@/lib/identity';
import { sampleEmployment, sampleFacts, sampleGovernment, sampleUniversity } from '@/lib/sample-identity';

const EMAIL = (id: string) => `${id}/email`;

export default function HomePage() {
  return (
    <div className="min-h-screen overflow-x-clip">
      <div className="mx-auto max-w-[1240px] px-5 md:px-8">
        <header className="flex h-16 items-center justify-between md:h-20">
          <Logo />
          <nav aria-label="Account" className="flex items-center gap-1">
            <ThemeToggle variant="icon" />
            {/* The dashboard lets a signed-in visitor straight through and sends others to sign in. */}
            <Link href="/dashboard" className={buttonClass('quiet', 'sm')}>
              Sign in
            </Link>
            <Link href="/register" className={buttonClass('secondary', 'sm')}>
              Create account
            </Link>
          </nav>
        </header>

        <section className="grid items-center gap-x-12 gap-y-14 pt-10 pb-16 lg:min-h-[calc(100vh-80px)] lg:grid-cols-[5fr_6fr] lg:pt-0 lg:pb-12">
          <div className="enter">
            <h1 className="text-[40px] leading-[1.06] font-medium tracking-[-0.02em] text-balance md:text-[60px] md:tracking-[-0.03em]">
              See what every ID says about you, and where they disagree
            </h1>
            <p className="mt-6 max-w-[34rem] text-lg leading-7 text-ink-2">
              UIGS reads your digital credentials into one graph, shows which issuer stands behind each fact, and lets
              you settle the ones that do not match.
            </p>
            <div className="mt-8">
              <TryDemoButton />
            </div>
            <p className="mt-4 text-sm leading-5 text-ink-3">
              The demo account is shared and reset every night, so use sample credentials only
            </p>
          </div>
          <HeroDocuments />
        </section>
      </div>

      <section className="border-y border-line bg-surface">
        <div className="mx-auto grid max-w-[1240px] items-center gap-x-16 gap-y-10 px-5 py-20 md:px-8 lg:grid-cols-[2fr_3fr] lg:py-24">
          <div>
            <h2 className="text-[32px] leading-10 font-medium tracking-[-0.01em] text-balance">Every fact, next to who states it</h2>
            <p className="mt-4 max-w-md text-base leading-6 text-ink-2">
              A degree, a job and a government ID each describe you in their own words. UIGS lines them up, so a date of
              birth backed by two issuers reads differently from an email that only one of them knows.
            </p>
          </div>
          <div className="overflow-hidden rounded-xl bg-surface ring-1 ring-line">
            <FactTable facts={sampleFacts.slice(0, 5)} linkDisputes={false} />
          </div>
        </div>
      </section>

      <section className="mx-auto grid max-w-[1240px] gap-x-16 gap-y-14 px-5 py-20 md:px-8 lg:grid-cols-2 lg:py-24">
        <div className="min-w-0">
          <h2 className="text-[32px] leading-10 font-medium tracking-[-0.01em] text-balance">You decide which value stands</h2>
          <p className="mt-4 max-w-md text-base leading-6 text-ink-2">
            When two credentials contradict each other, both are shown side by side with their issuers and dates. Your
            choice is recorded, and neither document is changed.
          </p>
          <ChoicePreview />
        </div>
        <div className="min-w-0">
          <h2 className="text-[32px] leading-10 font-medium tracking-[-0.01em] text-balance">It starts with a file</h2>
          <p className="mt-4 max-w-md text-base leading-6 text-ink-2">
            Add any W3C Verifiable Credential as JSON. You see it as a document first, and its claims join your graph
            within seconds of adding it.
          </p>
          <FilePreview />
        </div>
      </section>

      <footer className="border-t border-line">
        <div className="mx-auto flex max-w-[1240px] flex-wrap justify-between gap-4 px-5 py-8 text-sm leading-5 text-ink-3 md:px-8">
          <p>Unified Identity Graph System, an academic project</p>
          <Link href="/privacy" className="rounded-sm underline underline-offset-2 hover:text-ink">
            Privacy
          </Link>
        </div>
      </footer>
    </div>
  );
}

function ChoicePreview() {
  const email = sampleFacts.find((fact) => fact.attribute === 'email');
  return (
    <ul className="mt-8 divide-y divide-line rounded-xl bg-surface ring-1 ring-line">
      {email?.values.map(({ value, documents: [source] }) => (
        <li key={value} className="flex gap-3 px-5 py-4 text-sm leading-5">
          <span aria-hidden className="mt-1 h-3 w-2 shrink-0 rounded-[2px]" style={{ backgroundColor: source.ink }} />
          <span className="min-w-0">
            <span className="block font-medium break-words">{value}</span>
            <span className="block text-ink-2">
              {source.issuer}, issued {formatDate(source.issuedAt)}
            </span>
          </span>
        </li>
      ))}
    </ul>
  );
}

const FILE = `{
  "type": ["VerifiableCredential",
           "EmploymentCredential"],
  "issuer": "Example Tech Corp",
  "credentialSubject": {
    "name": "John Doe"
  }
}`;

function FilePreview() {
  return (
    <pre className="mt-8 overflow-x-auto rounded-xl bg-surface px-5 py-4 font-mono text-[13px] leading-6 text-ink-2 ring-1 ring-line max-sm:text-[11px]">
      {FILE}
    </pre>
  );
}

/** Three sample credentials on a desk, joined where two of them disagree. */
function HeroDocuments() {
  return (
    <div className="enter [animation-delay:80ms]">
      <ConflictThread className="mx-auto h-[580px] w-full max-w-[640px] max-sm:h-[640px]">
        <CredentialDocument
          document={sampleGovernment}
          maxClaims={4}
          className="absolute top-0 right-[5%] w-[45%] rotate-6 max-sm:hidden"
        />
        <CredentialDocument
          document={sampleUniversity}
          disputedClaimId={EMAIL(sampleUniversity.id)}
          maxClaims={3}
          className="absolute top-12 left-0 w-[45%] max-sm:top-0 max-sm:w-[82%]"
        />
        <CredentialDocument
          document={sampleEmployment}
          disputedClaimId={EMAIL(sampleEmployment.id)}
          maxClaims={3}
          className="absolute right-0 bottom-0 w-[45%] max-sm:w-[82%]"
        />
      </ConflictThread>
    </div>
  );
}
