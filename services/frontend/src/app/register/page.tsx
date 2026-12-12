import { AuthForm } from '@/components/session/AuthForm';
import { safeReturnPath } from '@/lib/return-path';

export const metadata = { title: 'Create account' };

export default async function RegisterPage({ searchParams }: PageProps<'/register'>) {
  const { next } = await searchParams;
  return <AuthForm mode="register" next={safeReturnPath(next)} />;
}
