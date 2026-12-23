import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { PrivacyProvider, PrivateValue, usePrivacy } from './Privacy';

function RevealAll() {
  const { revealed, setRevealed } = usePrivacy();
  return <button onClick={() => setRevealed(!revealed)}>toggle</button>;
}

describe('PrivateValue', () => {
  beforeEach(() => window.sessionStorage.clear());

  it('masks private values on the dashboard and reveals one per click', async () => {
    render(
      <PrivacyProvider>
        <p>
          <PrivateValue attribute="dateOfBirth" value="1995-06-15" />
        </p>
        <p>
          <PrivateValue attribute="documentNumber" value="GOV-123" />
        </p>
        <p>
          <PrivateValue attribute="name" value="John Doe" />
        </p>
      </PrivacyProvider>,
    );
    expect(screen.getByText('John Doe')).toBeTruthy();
    expect(screen.queryByText('15 Jun 1995')).toBeNull();

    await userEvent.click(screen.getByRole('button', { name: 'Show date of birth' }));
    expect(screen.getByText('15 Jun 1995')).toBeTruthy();
    expect(screen.queryByText('GOV-123')).toBeNull();
  });

  it('reveals everything with the switch', async () => {
    render(
      <PrivacyProvider>
        <RevealAll />
        <PrivateValue attribute="documentNumber" value="GOV-123" />
      </PrivacyProvider>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'toggle' }));
    expect(screen.getByText('GOV-123')).toBeTruthy();
  });

  // The switch is a preference for the tab. It used to live only in React state, so
  // leaving the dashboard and coming back - which mounts the layout again - hid values
  // the user had just revealed.
  it('is still on after leaving the dashboard and coming back', async () => {
    const first = render(
      <PrivacyProvider>
        <RevealAll />
        <PrivateValue attribute="documentNumber" value="GOV-123" />
      </PrivacyProvider>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'toggle' }));
    expect(screen.getByText('GOV-123')).toBeTruthy();
    first.unmount();

    render(
      <PrivacyProvider>
        <PrivateValue attribute="documentNumber" value="GOV-123" />
      </PrivacyProvider>,
    );
    expect(await screen.findByText('GOV-123')).toBeTruthy();
  });

  // Safari's private browsing and a full quota both accept reads and refuse writes. The
  // write then goes nowhere and the switch used to look dead: on, then immediately off.
  it('still turns on when storage refuses to save it', async () => {
    const refusing = {
      getItem: () => null,
      setItem: () => {
        throw new Error('QuotaExceededError');
      },
      removeItem: () => {},
      clear: () => {},
      key: () => null,
      length: 0,
    } as unknown as Storage;
    const original = Object.getOwnPropertyDescriptor(window, 'sessionStorage');
    Object.defineProperty(window, 'sessionStorage', { value: refusing, configurable: true });
    try {
      render(
        <PrivacyProvider>
          <RevealAll />
          <PrivateValue attribute="documentNumber" value="GOV-123" />
        </PrivacyProvider>,
      );
      await userEvent.click(screen.getByRole('button', { name: 'toggle' }));
      expect(screen.getByText('GOV-123')).toBeTruthy();
    } finally {
      if (original) Object.defineProperty(window, 'sessionStorage', original);
    }
  });

  it('starts hidden in a tab where it was never turned on', async () => {
    render(
      <PrivacyProvider>
        <PrivateValue attribute="documentNumber" value="GOV-123" />
      </PrivacyProvider>,
    );
    await screen.findByRole('button', { name: 'Show document number' });
    expect(screen.queryByText('GOV-123')).toBeNull();
  });

  it('shows sample data outside the dashboard as it is', () => {
    render(<PrivateValue attribute="dateOfBirth" value="1995-06-15" />);
    expect(screen.getByText('15 Jun 1995')).toBeTruthy();
  });
});
