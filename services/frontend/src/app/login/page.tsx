import { AuthForm } from '@/components/session/AuthForm';
import { safeReturnPath } from '@/lib/return-path';

export const metadata = { title: 'Sign in' };

export default async function LoginPage({ searchParams }: PageProps<'/login'>) {
  const { next, error } = await searchParams;
  return <AuthForm mode="login" next={safeReturnPath(next)} providerError={typeof error === 'string' ? error : undefined} />;
}
