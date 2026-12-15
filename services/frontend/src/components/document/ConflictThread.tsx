'use client';

import { useEffect, useRef, useState } from 'react';
import clsx from 'clsx';

interface Thread {
  path: string;
  ends: [number, number][];
}

/** Draws a red line between the two disputed claims inside it, wherever layout puts them. */
export function ConflictThread({ children, className }: { children: React.ReactNode; className?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [thread, setThread] = useState<Thread | null>(null);

  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const observer = new ResizeObserver(() => setThread(measure(root)));
    observer.observe(root);
    return () => observer.disconnect();
  }, []);

  return (
    <div ref={ref} className={clsx('relative', className)}>
      {children}
      {thread && (
        <svg aria-hidden className="pointer-events-none absolute inset-0 z-10 size-full overflow-visible">
          <path d={thread.path} fill="none" stroke="var(--ui-stamp)" strokeWidth="1.5" />
          {thread.ends.map(([x, y]) => (
            <circle key={`${x}-${y}`} cx={x} cy={y} r="4" fill="var(--ui-stamp)" stroke="var(--ui-surface)" strokeWidth="1.5" />
          ))}
        </svg>
      )}
    </div>
  );
}

function measure(root: HTMLElement): Thread | null {
  const rows = root.querySelectorAll<HTMLElement>('[data-disputed]');
  if (rows.length !== 2) return null;
  const origin = root.getBoundingClientRect();
  const [a, b] = [...rows].map((row) => row.getBoundingClientRect()).sort((x, y) => x.left - y.left || x.top - y.top);

  if (b.left >= a.right) {
    const [x1, y1] = [a.right - origin.left, a.top + a.height / 2 - origin.top];
    const [x2, y2] = [b.left - origin.left, b.top + b.height / 2 - origin.top];
    const bend = Math.max(24, (x2 - x1) / 2);
    return { path: `M${x1} ${y1}C${x1 + bend} ${y1} ${x2 - bend} ${y2} ${x2} ${y2}`, ends: [[x1, y1], [x2, y2]] };
  }
  // Stacked or overlapping documents: join the right edges with a loop.
  const [x1, y1] = [a.right - origin.left, a.top + a.height / 2 - origin.top];
  const [x2, y2] = [b.right - origin.left, b.top + b.height / 2 - origin.top];
  const out = Math.max(x1, x2) + 20;
  return { path: `M${x1} ${y1}C${out} ${y1} ${out} ${y2} ${x2} ${y2}`, ends: [[x1, y1], [x2, y2]] };
}
