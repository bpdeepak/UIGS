import clsx from 'clsx';

const base =
  'inline-flex items-center justify-center gap-2 rounded-lg font-medium whitespace-nowrap transition-[background-color,border-color,color,transform] duration-150 ease-out active:scale-[0.98] disabled:pointer-events-none disabled:opacity-50';

const variants = {
  primary: 'bg-accent text-accent-contrast hover:bg-accent-deep',
  secondary: 'bg-surface text-ink ring-1 ring-line-strong hover:bg-raised',
  quiet: 'text-ink-2 hover:bg-raised hover:text-ink',
};

const sizes = { sm: 'h-9 px-3 text-sm', md: 'h-10 px-4 text-sm', lg: 'h-12 px-5 text-base', icon: 'size-10' };

/** Shared by buttons and links, so it returns classes rather than an element. */
export function buttonClass(
  variant: keyof typeof variants = 'primary',
  size: keyof typeof sizes = 'md',
  className?: string,
): string {
  return clsx(base, variants[variant], sizes[size], className);
}
