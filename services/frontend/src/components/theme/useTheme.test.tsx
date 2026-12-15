import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { applyTheme, currentTheme, THEME_STORAGE_KEY, useTheme } from './useTheme';
import { ThemeToggle } from './ThemeToggle';

function Probe() {
  const { theme } = useTheme();
  return <p>theme: {theme}</p>;
}

afterEach(() => {
  document.documentElement.classList.remove('dark');
  document.documentElement.style.colorScheme = '';
  window.localStorage.clear();
});

describe('theme', () => {
  it('reads the class the inline script already put on the document', () => {
    applyTheme('dark');
    expect(currentTheme()).toBe('dark');
    expect(document.documentElement.style.colorScheme).toBe('dark');
  });

  it('switches the document and remembers the choice', async () => {
    render(
      <>
        <ThemeToggle variant="icon" />
        <Probe />
      </>,
    );
    expect(screen.getByText('theme: light')).toBeTruthy();

    await userEvent.click(screen.getByRole('switch', { name: 'Dark mode' }));

    expect(screen.getByText('theme: dark')).toBeTruthy();
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('dark');
  });

  it('follows a theme chosen in another tab', () => {
    render(<Probe />);

    act(() => {
      window.localStorage.setItem(THEME_STORAGE_KEY, 'dark');
      window.dispatchEvent(new StorageEvent('storage', { key: THEME_STORAGE_KEY, newValue: 'dark' }));
    });

    expect(screen.getByText('theme: dark')).toBeTruthy();
  });

  it('labels the sidebar toggle with the state it is in', async () => {
    render(<ThemeToggle />);
    const toggle = screen.getByRole('switch', { name: 'Dark mode' });
    expect(toggle.getAttribute('aria-checked')).toBe('false');

    await userEvent.click(toggle);

    expect(toggle.getAttribute('aria-checked')).toBe('true');
  });
});
