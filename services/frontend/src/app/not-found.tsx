import Link from 'next/link';
import { Logo } from '@/components/ui/Logo';
import { EmptyState } from '@/components/ui/PageState';
import { buttonClass } from '@/components/ui/button';

export const metadata = { title: 'Page not found' };

export default function NotFound() {
  return (
    <div className="flex min-h-screen flex-col">
      <div className="px-5 pt-5">
        <Logo />
      </div>
      <EmptyState
        title="This page does not exist"
        action={
          <Link href="/" className={buttonClass('secondary')}>
            Go to the start page
          </Link>
        }
      >
        The address may be mistyped, or the page may have moved
      </EmptyState>
    </div>
  );
}
