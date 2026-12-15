'use client';

import clsx from 'clsx';
import { Moon, Sun } from 'lucide-react';
import { useTheme } from './useTheme';

interface ThemeToggleProps {
  /** A labelled row in the sidebar, or a bare icon in a page header. */
  variant?: 'row' | 'icon';
  className?: string;
}

/** Switches between light and dark, and remembers the choice. */
export function ThemeToggle({ variant = 'row', className }: ThemeToggleProps) {
  const { theme, setTheme } = useTheme();
  const dark = theme === 'dark';
  const Icon = dark ? Sun : Moon;
  const next = dark ? 'Switch to light mode' : 'Switch to dark mode';

  if (variant === 'icon') {
    return (
      <button
        type="button"
        role="switch"
        aria-checked={dark}
        aria-label="Dark mode"
        title={next}
        onClick={() => setTheme(dark ? 'light' : 'dark')}
        className={clsx(
          'grid size-10 place-items-center rounded-lg text-ink-2 transition-colors duration-150 hover:bg-raised hover:text-ink',
          className,
        )}
      >
        <Icon size={18} strokeWidth={1.5} />
      </button>
    );
  }

  return (
    <button
      type="button"
      role="switch"
      aria-checked={dark}
      title={next}
      onClick={() => setTheme(dark ? 'light' : 'dark')}
      className={clsx(
        'flex h-9 w-full items-center gap-2.5 rounded-lg px-2 text-sm text-ink-2 transition-colors duration-150 hover:bg-raised hover:text-ink',
        className,
      )}
    >
      <Icon aria-hidden size={18} strokeWidth={1.5} className="text-ink-3" />
      <span className="flex-1 text-left">Dark mode</span>
      <span
        aria-hidden
        className={clsx(
          'relative h-5 w-9 shrink-0 rounded-full transition-colors duration-150',
          dark ? 'bg-accent' : 'bg-line-strong',
        )}
      >
        <span
          className={clsx(
            'absolute top-0.5 left-0.5 size-4 rounded-full bg-surface transition-transform duration-150',
            dark && 'translate-x-4',
          )}
        />
      </span>
    </button>
  );
}
