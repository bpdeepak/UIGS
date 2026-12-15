'use client';

import { createContext, useContext, useState } from 'react';
import { Eye } from 'lucide-react';
import { attributeLabel, formatValue, isPrivate, MASK } from '@/lib/identity';

interface Privacy {
  revealed: boolean;
  setRevealed: (revealed: boolean) => void;
}

// Outside the dashboard (landing page, sign-in) only sample data is shown, so nothing is hidden.
const PrivacyContext = createContext<Privacy>({ revealed: true, setRevealed: () => {} });

/** Hides private values on every dashboard page until the user reveals them. Not remembered across loads. */
export function PrivacyProvider({ children }: { children: React.ReactNode }) {
  const [revealed, setRevealed] = useState(false);
  return <PrivacyContext value={{ revealed, setRevealed }}>{children}</PrivacyContext>;
}

export function usePrivacy(): Privacy {
  return useContext(PrivacyContext);
}

/** A claim value; private ones show a mask that reveals this one value when clicked. */
export function PrivateValue({ attribute, value }: { attribute: string; value: string }) {
  const { revealed } = usePrivacy();
  const [shown, setShown] = useState(false);
  if (revealed || shown || !isPrivate(attribute)) return <>{formatValue(value)}</>;
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation(); // inside clickable rows and cards
        setShown(true);
      }}
      aria-label={`Show ${attributeLabel(attribute).toLowerCase()}`}
      title={`Show ${attributeLabel(attribute).toLowerCase()}`}
      className="group inline-flex items-center gap-1 rounded-sm text-ink-3 underline decoration-dotted decoration-ink-3 underline-offset-2 transition-colors duration-150 hover:text-ink hover:decoration-ink"
    >
      <span className="tracking-[0.15em]">{MASK}</span>
      {/* The mask used to be a button with nothing to say it could be pressed. */}
      <Eye aria-hidden size={12} strokeWidth={1.5} className="shrink-0" />
    </button>
  );
}
