import Link from 'next/link';
import { Logo } from '@/components/ui/Logo';
import { ThemeToggle } from '@/components/theme/ThemeToggle';

export const metadata = { title: 'Privacy' };

// Shown on the page; requests to see or delete data go here.
const CONTACT_EMAIL = 'bpdeepak49@gmail.com';

const SECTIONS: { title: string; body: React.ReactNode }[] = [
  {
    title: 'What UIGS is',
    body: (
      <p>
        UIGS is an academic project. It reads digital credentials you add, shows what each one says about you and
        where they disagree. It is not a commercial service and has no advertising.
      </p>
    ),
  },
  {
    title: 'What is stored',
    body: (
      <ul className="list-disc space-y-2 pl-5">
        <li>Your account: email address, display name and a hashed password. Passwords are never stored as you type them.</li>
        <li>
          If you sign in with Google: your Google account ID, email, name and profile picture address, as Google sends
          them.
        </li>
        <li>Every credential you add, exactly as uploaded, and the facts read from it.</li>
        <li>Your decisions when you settle a conflict between two credentials.</li>
        <li>
          Your IP address, in request logs and for a few minutes in rate limits that stop one visitor from flooding the
          service.
        </li>
      </ul>
    ),
  },
  {
    title: 'The demo account',
    body: (
      <p>
        The demo account is shared by everyone who clicks Try the demo. Anything added to it can be seen by other
        visitors until it is reset every night. Only add sample data to it.
      </p>
    ),
  },
  {
    title: 'Where it is kept',
    body: (
      <p>
        The service runs on Vercel and Render. Data is stored with Neon (accounts and the history of what you added),
        Neo4j Aura (your identity graph), Upstash (short-lived rate limits and caches) and CloudAMQP (messages between
        the services). Each provider processes data on our behalf.
      </p>
    ),
  },
  {
    title: 'Cookies',
    body: (
      <p>
        UIGS sets only the cookies that keep you signed in, plus one that lasts ten minutes during Google sign-in. There
        are no analytics or tracking cookies.
      </p>
    ),
  },
  {
    title: 'Seeing or deleting your data',
    body: (
      <p>
        You can see everything you added on the Activity page. There is no button to delete your account yet: email{' '}
        <a href={`mailto:${CONTACT_EMAIL}`} className="font-medium text-accent-ink underline underline-offset-2">
          {CONTACT_EMAIL}
        </a>{' '}
        from the address you signed up with and your account and everything in it will be deleted.
      </p>
    ),
  },
];

export default function PrivacyPage() {
  return (
    <div className="min-h-screen">
      <header className="mx-auto flex h-16 w-full max-w-[1240px] items-center justify-between px-5 md:h-20 md:px-8">
        <Link href="/" className="rounded-md">
          <Logo />
        </Link>
        <ThemeToggle variant="icon" />
      </header>
      <main className="mx-auto max-w-2xl px-5 pt-8 pb-24 md:px-8">
        <h1 className="text-[32px] leading-10 font-medium tracking-[-0.01em]">Privacy</h1>
        <p className="mt-2 text-sm leading-5 text-ink-3">Last updated 13 December 2026</p>
        <div className="mt-10 space-y-8 text-base leading-7 text-ink-2">
          {SECTIONS.map(({ title, body }) => (
            <section key={title}>
              <h2 className="mb-2 text-lg leading-6 font-medium text-ink">{title}</h2>
              {body}
            </section>
          ))}
        </div>
      </main>
    </div>
  );
}
