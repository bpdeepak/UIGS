import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { PrivacyProvider, PrivateValue, usePrivacy } from './Privacy';

function RevealAll() {
  const { revealed, setRevealed } = usePrivacy();
  return <button onClick={() => setRevealed(!revealed)}>toggle</button>;
}

describe('PrivateValue', () => {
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

  it('shows sample data outside the dashboard as it is', () => {
    render(<PrivateValue attribute="dateOfBirth" value="1995-06-15" />);
    expect(screen.getByText('15 Jun 1995')).toBeTruthy();
  });
});
