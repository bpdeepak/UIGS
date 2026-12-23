'use client';

import { createContext, useCallback, useContext, useRef, useState, useSyncExternalStore } from 'react';
import { Eye } from 'lucide-react';
import { attributeLabel, formatValue, isPrivate, MASK } from '@/lib/identity';

interface Privacy {
  revealed: boolean;
  setRevealed: (revealed: boolean) => void;
}

// Outside the dashboard (landing page, sign-in) only sample data is shown, so nothing is hidden.
const PrivacyContext = createContext<Privacy>({ revealed: true, setRevealed: () => {} });

// REVEALED_KEY holds the switch for one tab: private details are not remembered across
// sessions on purpose, and a tab is the longest a revealed state should survive.
const REVEALED_KEY = 'uigs:private-details';
// CHANGED is the in-tab notification. The browser's own storage event never fires in the
// tab that did the writing, so the store has to say so itself.
const CHANGED = 'uigs:private-details-changed';

function subscribe(onChange: () => void): () => void {
  window.addEventListener(CHANGED, onChange);
  return () => window.removeEventListener(CHANGED, onChange);
}

/**
 * Hides private values on every dashboard page until the user reveals them.
 *
 * The choice belongs to the tab, not to one page. Held in React state alone it was
 * forgotten whenever the dashboard layout mounted again - which is what leaving a page
 * and coming back does - so the user had to reveal the same values twice. It lives in
 * sessionStorage now, read through an external store: nothing writes state after mount,
 * so there is no cascading render, and the server snapshot is "hidden", which is what
 * the server rendered, so hydration matches.
 */
export function PrivacyProvider({ children }: { children: React.ReactNode }) {
  // Storage that refuses writes - Safari private browsing, a full quota - would otherwise
  // make the switch look dead: the write is dropped and the next read sees the old value
  // again. This is the answer for this mount when that happens, and it is consulted before
  // storage, so a refused write is still a write the user can see.
  const refused = useRef<boolean | null>(null);

  const read = useCallback(() => {
    if (refused.current !== null) return refused.current;
    try {
      return window.sessionStorage.getItem(REVEALED_KEY) === 'true';
    } catch {
      return false;
    }
  }, []);

  const setRevealed = useCallback((next: boolean) => {
    refused.current = next;
    try {
      window.sessionStorage.setItem(REVEALED_KEY, String(next));
    } catch {
      // Kept in the ref instead; the switch still works until this mount goes away.
    }
    window.dispatchEvent(new Event(CHANGED));
  }, []);

  const revealed = useSyncExternalStore(subscribe, read, () => false);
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
