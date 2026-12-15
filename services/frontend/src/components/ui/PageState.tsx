import { CircleAlert, LoaderCircle } from 'lucide-react';
import { buttonClass } from './button';

export function Loading({ label, children }: { label: string; children?: React.ReactNode }) {
  return (
    <div className="flex min-h-72 flex-1 flex-col items-center justify-center gap-3 p-6 text-center" role="status">
      <LoaderCircle aria-hidden size={18} strokeWidth={1.5} className="animate-spin text-accent-ink" />
      <p className="text-sm text-ink-2">{label}</p>
      {children}
    </div>
  );
}

interface MessageProps {
  title: string;
  children?: React.ReactNode;
  action?: React.ReactNode;
}

export function EmptyState({ title, children, action }: MessageProps) {
  return (
    <div className="flex min-h-72 flex-1 flex-col items-center justify-center px-6 py-12 text-center">
      <BlankDocument />
      <h2 className="mt-6 text-lg leading-6 font-medium">{title}</h2>
      {children && <p className="mt-2 max-w-sm text-balance text-sm leading-5 text-ink-2">{children}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

export function ErrorState({ title, message, onRetry }: { title: string; message?: string; onRetry: () => void }) {
  return (
    <div role="alert" className="flex min-h-72 flex-1 flex-col items-center justify-center px-6 py-12 text-center">
      <CircleAlert aria-hidden size={18} strokeWidth={1.5} className="text-stamp" />
      <h2 className="mt-3 text-lg leading-6 font-medium">{title}</h2>
      {message && <p className="mt-2 max-w-sm text-sm leading-5 text-ink-2">{message}</p>}
      <button onClick={onRetry} className={buttonClass('secondary', 'md', 'mt-5')}>
        Try again
      </button>
    </div>
  );
}

/** An unissued credential: the document shape with nothing filled in. */
function BlankDocument() {
  return (
    <div aria-hidden className="w-36 overflow-hidden rounded-lg bg-paper shadow-sheet ring-1 ring-line">
      <div className="h-9 bg-raised" />
      <div className="space-y-2 p-3">
        <div className="h-1.5 w-12 rounded-full bg-raised" />
        <div className="h-1.5 w-20 rounded-full bg-raised" />
        <div className="h-1.5 w-16 rounded-full bg-raised" />
      </div>
      <p className="overflow-hidden border-t border-line px-3 py-1.5 font-mono text-[9px] leading-3 text-ink-3/60">
        {'<'.repeat(30)}
      </p>
    </div>
  );
}
