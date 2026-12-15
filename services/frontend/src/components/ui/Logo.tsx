/** A document with a graph node on its corner. */
export function Logo() {
  return (
    <span className="inline-flex items-center gap-2.5 text-ink">
      <svg aria-hidden viewBox="0 0 24 24" className="size-6 text-accent-ink" fill="none">
        <rect x="3" y="2" width="14" height="19" rx="3" fill="currentColor" />
        <path d="M6.5 7h7M6.5 11h4" stroke="white" strokeWidth="1.5" strokeLinecap="round" />
        <circle cx="17" cy="16" r="5" fill="currentColor" stroke="var(--ui-canvas)" strokeWidth="2" />
      </svg>
      <span className="text-[17px] leading-none font-semibold">UIGS</span>
    </span>
  );
}
