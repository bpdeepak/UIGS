'use client';

import { useCallback, useMemo, useSyncExternalStore } from 'react';

export type Theme = 'light' | 'dark';

/** Where the visitor's explicit choice is kept. No entry means "follow the system". */
export const THEME_STORAGE_KEY = 'uigs-theme';

// The theme is the class on <html>, which the inline script sets before the first
// paint. React reads that class rather than owning it, so a component mounting
// later (a toggle in a header, a canvas that needs colours) sees the same theme.
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((listener) => listener());

function subscribe(onChange: () => void): () => void {
  listeners.add(onChange);
  // Another tab switching the theme changes the shared document class.
  const onStorage = (event: StorageEvent) => {
    if (event.key !== THEME_STORAGE_KEY) return;
    applyTheme(event.newValue === 'dark' ? 'dark' : 'light');
    onChange();
  };
  window.addEventListener('storage', onStorage);
  return () => {
    listeners.delete(onChange);
    window.removeEventListener('storage', onStorage);
  };
}

/** The theme the document is already showing. */
export function currentTheme(): Theme {
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light';
}

/** On the server there is no document; the inline script decides before the first paint. */
const serverTheme = (): Theme => 'light';

export function applyTheme(theme: Theme): void {
  const root = document.documentElement;
  root.classList.toggle('dark', theme === 'dark');
  root.style.colorScheme = theme;
}

export function useTheme(): { theme: Theme; setTheme: (theme: Theme) => void } {
  const theme = useSyncExternalStore(subscribe, currentTheme, serverTheme);

  const setTheme = useCallback((next: Theme) => {
    applyTheme(next);
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // Private mode: the choice holds for this page and is not remembered.
    }
    notify();
  }, []);

  return useMemo(() => ({ theme, setTheme }), [theme, setTheme]);
}
