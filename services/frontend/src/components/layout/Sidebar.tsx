'use client';

import { useState } from 'react';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useQuery } from '@tanstack/react-query';
import {
  Eye,
  EyeOff,
  FilePlus2,
  GitCompareArrows,
  History,
  LayoutDashboard,
  Link2,
  LogOut,
  Menu,
  Network,
  X,
} from 'lucide-react';
import { usePrivacy } from '@/components/privacy/Privacy';
import clsx from 'clsx';
import { fetchMe, signOut } from '@/lib/api-client';
import { useGraph } from '@/hooks/useGraph';
import { Logo } from '@/components/ui/Logo';
import { ThemeToggle } from '@/components/theme/ThemeToggle';

const navItems = [
  { href: '/dashboard', label: 'Dashboard', icon: LayoutDashboard },
  { href: '/dashboard/graph', label: 'Identity graph', icon: Network },
  { href: '/dashboard/conflicts', label: 'Conflicts', icon: GitCompareArrows },
  { href: '/dashboard/suggestions', label: 'Suggestions', icon: Link2 },
  { href: '/dashboard/upload', label: 'Add credential', icon: FilePlus2 },
  { href: '/dashboard/activity', label: 'Activity', icon: History },
];

export function Sidebar() {
  const pathname = usePathname();
  const [open, setOpen] = useState(false);
  const { disputes } = useGraph();
  const [signOutFailed, setSignOutFailed] = useState(false);
  const me = useQuery({ queryKey: ['me'], queryFn: fetchMe, staleTime: Infinity });
  const MenuIcon = open ? X : Menu;
  const { revealed, setRevealed } = usePrivacy();
  const PrivacyIcon = revealed ? EyeOff : Eye;

  return (
    <aside className="z-20 flex shrink-0 flex-col border-line bg-canvas max-md:border-b md:sticky md:top-0 md:h-screen md:w-60 md:border-r">
      <div className="flex h-14 items-center justify-between px-5 md:h-16">
        <Link href="/" className="rounded-md">
          <Logo />
        </Link>
        <button
          onClick={() => setOpen(!open)}
          aria-expanded={open}
          aria-controls="main-menu"
          aria-label={open ? 'Close menu' : 'Open menu'}
          className="-mr-2 grid size-10 place-items-center rounded-lg text-ink-2 hover:bg-raised md:hidden"
        >
          <MenuIcon size={18} strokeWidth={1.5} />
        </button>
      </div>

      <div id="main-menu" className={clsx('flex-1 flex-col md:flex', open ? 'flex' : 'hidden')}>
        <nav aria-label="Main" className="space-y-0.5 px-3 pt-2">
          {navItems.map(({ href, label, icon: Icon }) => {
            const active = pathname === href;
            return (
              <Link
                key={href}
                href={href}
                onClick={() => setOpen(false)}
                aria-current={active ? 'page' : undefined}
                className={clsx(
                  'flex h-9 items-center gap-2.5 rounded-lg px-2 text-sm transition-colors duration-150 max-md:h-11',
                  active
                    ? 'bg-surface font-medium text-ink ring-1 ring-line'
                    : 'text-ink-2 hover:bg-raised hover:text-ink',
                )}
              >
                <Icon aria-hidden size={18} strokeWidth={1.5} className={active ? 'text-accent-ink' : 'text-ink-3'} />
                <span className="flex-1">{label}</span>
                {href === '/dashboard/conflicts' && disputes.length > 0 && (
                  <span className="pr-1 font-mono text-xs font-medium text-stamp tabular-nums">
                    {disputes.length}
                    <span className="sr-only"> open</span>
                  </span>
                )}
              </Link>
            );
          })}
        </nav>

        <div className="mt-auto p-3 max-md:mt-3 max-md:border-t max-md:border-line">
          <ThemeToggle className="mb-2" />
          <button
            onClick={() => setRevealed(!revealed)}
            aria-pressed={revealed}
            className="mb-2 flex h-9 w-full items-center gap-2.5 rounded-lg px-2 text-sm text-ink-2 transition-colors duration-150 hover:bg-raised hover:text-ink"
          >
            <PrivacyIcon aria-hidden size={18} strokeWidth={1.5} className="text-ink-3" />
            {revealed ? 'Hide private details' : 'Show private details'}
          </button>
          {me.data && (
            <div className="px-2 pb-2">
              <p className="truncate text-sm leading-5">{me.data.display_name || me.data.email || 'Signed in'}</p>
              {me.data.display_name && me.data.email && (
                <p className="truncate text-xs leading-4 text-ink-3">{me.data.email}</p>
              )}
            </div>
          )}
          <button
            onClick={async () => {
              setSignOutFailed(false);
              try {
                await signOut();
                window.location.assign('/');
              } catch {
                setSignOutFailed(true);
              }
            }}
            className="flex h-9 w-full items-center gap-2.5 rounded-lg px-2 text-sm text-ink-2 transition-colors duration-150 hover:bg-raised hover:text-ink"
          >
            <LogOut aria-hidden size={18} strokeWidth={1.5} className="text-ink-3" />
            Sign out
          </button>
          {signOutFailed && (
            <p role="alert" className="px-2 pt-1 text-xs leading-4 text-stamp">
              You are still signed in, try again
            </p>
          )}
        </div>
      </div>
    </aside>
  );
}
