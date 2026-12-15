'use client';

import { useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CredentialDocument } from '@/components/document/CredentialDocument';
import { Logo } from '@/components/ui/Logo';
import { buttonClass } from '@/components/ui/button';
import { fetchProviders, register, signIn, wakeGraphEngine } from '@/lib/api-client';
import { ThemeToggle } from '@/components/theme/ThemeToggle';
import { WakingNotice } from './WakingNotice';

const COPY = {
  login: {
    title: 'Sign in',
    submit: 'Sign in',
    pending: 'Signing in',
    other: { text: 'New here?', link: 'Create an account', href: '/register' },
  },
  register: {
    title: 'Create your account',
    submit: 'Create account',
    pending: 'Creating your account',
    other: { text: 'Already have an account?', link: 'Sign in', href: '/login' },
  },
};

const MIN_PASSWORD = 10; // the ingestion service enforces the same limits
const MAX_PASSWORD = 72;

interface AuthFormProps {
  mode: 'login' | 'register';
  /** Where to go afterwards. */
  next: string;
  /** Error code from a failed Google sign-in. */
  providerError?: string;
}

export function AuthForm({ mode, next, providerError }: AuthFormProps) {
  const copy = COPY[mode];
  const router = useRouter();
  const queryClient = useQueryClient();
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const providers = useQuery({ queryKey: ['providers'], queryFn: fetchProviders, staleTime: Infinity });

  const submit = useMutation({
    mutationFn: () => {
      wakeGraphEngine();
      const account = { email: email.trim(), password };
      return mode === 'login' ? signIn(account) : register({ ...account, display_name: name.trim() });
    },
    onSuccess: () => {
      queryClient.clear(); // may hold another account's data
      router.push(next);
    },
  });
  const pending = submit.isPending || submit.isSuccess;
  const error = submit.error?.message ?? (submit.isIdle && providerError ? providerMessage(providerError) : undefined);

  return (
    <div className="flex min-h-screen flex-col">
      <header className="mx-auto flex h-16 w-full max-w-[1240px] items-center justify-between px-5 md:h-20 md:px-8">
        <Link href="/" className="rounded-md">
          <Logo />
        </Link>
        <ThemeToggle variant="icon" />
      </header>
      <main className="mx-auto grid w-full max-w-[960px] flex-1 items-center gap-20 px-5 py-8 lg:grid-cols-[1fr_360px] lg:pb-28">
        <div className="enter w-full max-w-sm max-lg:mx-auto max-lg:self-start">
          <h1 className="text-[32px] leading-10 font-medium tracking-[-0.01em]">{copy.title}</h1>
          <p className="mt-2 text-sm leading-5 text-ink-2">
            {copy.other.text}{' '}
            <Link
              href={`${copy.other.href}?next=${encodeURIComponent(next)}`}
              className="rounded-sm font-medium text-accent-ink underline underline-offset-2 hover:text-accent-ink"
            >
              {copy.other.link}
            </Link>
          </p>

          {error && (
            <p role="alert" className="mt-6 rounded-lg bg-stamp-wash px-4 py-3 text-sm leading-5 text-stamp">
              {error}
            </p>
          )}

          {providers.data?.google && (
            // A full page load: the next stop is Google, not a page of this app.
            <a
              href="/auth/oidc/google/login"
              className={buttonClass('secondary', 'lg', 'mt-6 w-full')}
            >
              Continue with Google
            </a>
          )}

          <form
            className="mt-6 space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (!pending) submit.mutate();
            }}
          >
            {mode === 'register' && (
              <Field label="Name" name="name" autoComplete="name" maxLength={100} value={name} onChange={setName} />
            )}
            <Field
              label="Email"
              name="email"
              type="email"
              autoComplete="email"
              required
              value={email}
              onChange={setEmail}
            />
            <Field
              label="Password"
              name="password"
              type="password"
              autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
              required
              minLength={mode === 'register' ? MIN_PASSWORD : undefined}
              maxLength={MAX_PASSWORD}
              hint={mode === 'register' ? `At least ${MIN_PASSWORD} characters` : undefined}
              value={password}
              onChange={setPassword}
            />
            <button type="submit" disabled={pending} className={buttonClass('primary', 'lg', 'mt-2 w-full')}>
              {pending ? copy.pending : copy.submit}
            </button>
          </form>
          {mode === 'register' && (
            <p className="mt-4 text-xs leading-4 text-ink-3">
              What is stored and how to delete it:{' '}
              <Link href="/privacy" className="underline underline-offset-2 hover:text-ink">
                Privacy
              </Link>
            </p>
          )}
          {pending && (
            <div className="mt-3">
              <WakingNotice afterMs={3000} />
            </div>
          )}
        </div>

        <div aria-hidden className="max-lg:hidden">
          <AccountDocument name={mode === 'register' ? name : undefined} email={email} />
        </div>
      </main>
    </div>
  );
}

interface FieldProps extends Omit<React.ComponentProps<'input'>, 'onChange'> {
  label: string;
  name: string;
  hint?: string;
  onChange: (value: string) => void;
}

function Field({ label, hint, name, onChange, ...input }: FieldProps) {
  return (
    <div>
      <label htmlFor={name} className="text-sm leading-5 font-medium">
        {label}
      </label>
      <input
        id={name}
        name={name}
        aria-describedby={hint && `${name}-hint`}
        onChange={(e) => onChange(e.target.value)}
        className="mt-1.5 block h-11 w-full rounded-lg border border-line-strong bg-surface px-3 text-base text-ink transition-colors duration-150 hover:border-ink-3"
        {...input}
      />
      {hint && (
        <p id={`${name}-hint`} className="mt-1.5 text-xs leading-4 text-ink-3">
          {hint}
        </p>
      )}
    </div>
  );
}

/** The account as a document that fills in as the visitor types. */
function AccountDocument({ name, email }: { name?: string; email: string }) {
  return (
    <CredentialDocument
      document={{
        id: 'account',
        type: 'Your account',
        issuer: 'UIGS',
        issuerId: 'uigs',
        expired: false,
        ink: '#17573f',
        claims: [
          ...(name === undefined ? [] : [{ id: 'name', attribute: 'name', value: name || ' ' }]),
          { id: 'email', attribute: 'email', value: email || ' ' },
        ],
      }}
      className="rotate-2"
    />
  );
}

function providerMessage(code: string): string {
  if (code === 'google_access_denied') return 'Google sign-in was cancelled';
  if (code === 'invalid_state') return 'Google sign-in took too long, try again';
  return 'Google sign-in did not work, try again';
}
