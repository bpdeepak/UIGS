'use client';

import { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { Eye } from 'lucide-react';
import { attributeLabel, formatValue, isPrivate, MASK } from '@/lib/identity';

interface Privacy {
  revealed: boolean;
  setRevealed: (revealed: boolean) => void;
}

// Outside the dashboard (landing page, sign-in) only sample data is shown, so nothing is hidden.
const PrivacyContext = createContext<Privacy>({ revealed: true, setRevealed: () => {} });

// REVEALED_KEY holds the switch for one tab. Private details are not remembered across
// sessions on purpose; a tab is the longest a revealed state should survive.
const REVEALED_KEY = 'uigs:private-details';

function remembered(): boolean {
  try {
    return window.sessionStorage.getItem(REVEALED_KEY) === 'true';
  } catch {
    return false; // storage blocked (private mode, cookies off): the switch still works for this page
  }
}

/**
 * Hides private values on every dashboard page until the user reveals them.
 *
 * The choice belongs to the tab, not to one page. Held in React state alone it was
 * forgotten whenever the dashboard layout mounted again - which is what "navigate away
 * and come back" does - so the user had to reveal the same values twice. sessionStorage
 * keeps it across navigations and reloads in this tab and drops it when the tab closes.
 */
export function PrivacyProvider({ children }: { children: React.ReactNode }) {
  const [revealed, setRevealedState] = useState(false);

  // Read after mount rather than in the initial state: the server renders this tree too,
  // and sessionStorage does not exist there. One frame of masked values is the price of
  // rendering the same markup on both sides.
  useEffect(() => {
    if (remembered()) setRevealedState(true);
  }, []);

  const setRevealed = useCallback((next: boolean) => {
    setRevealedState(next);
    try {
      window.sessionStorage.setItem(REVEALED_KEY, String(next));
    } catch {
      // Storage refused it; the switch still works until this page goes away.
    }
  }, []);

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
