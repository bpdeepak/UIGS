import Link from 'next/link';
import { Plus, RefreshCw } from 'lucide-react';
import { buttonClass } from '@/components/ui/button';

interface HeaderProps {
  title: string;
  description?: string;
  onRefresh?: () => void;
  isRefreshing?: boolean;
  showAdd?: boolean;
}

export function Header({ title, description, onRefresh, isRefreshing, showAdd }: HeaderProps) {
  return (
    <header className="flex items-start justify-between gap-6">
      <div>
        <h1 className="text-[28px] leading-9 font-medium tracking-[-0.01em]">{title}</h1>
        {description && <p className="mt-1 text-sm leading-5 text-ink-2">{description}</p>}
      </div>
      <div className="flex shrink-0 items-center gap-2">
        {onRefresh && (
          <button
            onClick={onRefresh}
            disabled={isRefreshing}
            aria-label="Refresh"
            title="Refresh"
            className={buttonClass('quiet', 'icon')}
          >
            <RefreshCw size={18} strokeWidth={1.5} className={isRefreshing ? 'animate-spin' : undefined} />
          </button>
        )}
        {showAdd && (
          <Link href="/dashboard/upload" className={buttonClass('primary')}>
            <Plus aria-hidden size={18} strokeWidth={1.5} />
            <span className="max-sm:sr-only">Add credential</span>
          </Link>
        )}
      </div>
    </header>
  );
}
