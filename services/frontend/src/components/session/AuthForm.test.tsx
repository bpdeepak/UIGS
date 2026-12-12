import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { json, mockApi, newQueryClient, sent } from '@/test/utils';
import { AuthForm } from './AuthForm';

const push = vi.fn();
vi.mock('next/navigation', () => ({ useRouter: () => ({ push }) }));

function renderForm(props: Partial<React.ComponentProps<typeof AuthForm>> = {}) {
  render(
    <QueryClientProvider client={newQueryClient()}>
      <AuthForm mode="login" next="/dashboard/conflicts" {...props} />
    </QueryClientProvider>,
  );
}

async function fillIn(email: string, password: string) {
  await userEvent.type(screen.getByLabelText('Email'), email);
  await userEvent.type(screen.getByLabelText('Password'), password);
}

describe('AuthForm', () => {
  beforeEach(() => push.mockReset());

  it('signs in and returns to the page the visitor wanted', async () => {
    const api = mockApi({
      '/api/v1/auth/providers': () => json(200, { google: false, demo: true }),
      '/api/graph/health': () => json(200, {}),
      '/api/v1/auth/login': () => json(200, { user_id: 'u' }),
    });
    renderForm();
    await fillIn('asha@example.com', 'a long password');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    await vi.waitFor(() => expect(push).toHaveBeenCalledWith('/dashboard/conflicts'));
    expect(sent(api, '/api/v1/auth/login')).toEqual([{ email: 'asha@example.com', password: 'a long password' }]);
  });

  it('shows a wrong password as an answer, not as an expired session', async () => {
    const api = mockApi({
      '/api/v1/auth/providers': () => json(200, { google: false, demo: true }),
      '/api/graph/health': () => json(200, {}),
      '/api/v1/auth/login': () => json(401, { error: 'invalid_credentials', message: 'Email or password is incorrect' }),
    });
    renderForm();
    await fillIn('asha@example.com', 'wrong password');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    expect((await screen.findByRole('alert')).textContent).toBe('Email or password is incorrect');
    expect(sent(api, '/api/v1/auth/refresh')).toEqual([]);
    expect(push).not.toHaveBeenCalled();
  });

  it('registers with the name', async () => {
    const api = mockApi({
      '/api/v1/auth/providers': () => json(200, { google: false, demo: true }),
      '/api/graph/health': () => json(200, {}),
      '/api/v1/auth/register': () => json(201, { user_id: 'u' }),
    });
    renderForm({ mode: 'register' });
    await userEvent.type(screen.getByLabelText('Name'), 'Asha Rao');
    await fillIn(' asha@example.com ', 'a long password');
    await userEvent.click(screen.getByRole('button', { name: 'Create account' }));

    await vi.waitFor(() => expect(push).toHaveBeenCalled());
    expect(sent(api, '/api/v1/auth/register')).toEqual([
      { email: 'asha@example.com', password: 'a long password', display_name: 'Asha Rao' },
    ]);
  });

  it('offers Google only when the server has it', async () => {
    mockApi({ '/api/v1/auth/providers': () => json(200, { google: true, demo: true }) });
    renderForm();
    const google = await screen.findByRole('link', { name: 'Continue with Google' });
    expect(google.getAttribute('href')).toBe('/auth/oidc/google/login');
  });

  it('explains a cancelled Google sign-in', () => {
    mockApi({ '/api/v1/auth/providers': () => json(200, { google: true, demo: true }) });
    renderForm({ providerError: 'google_access_denied' });
    expect(screen.getByRole('alert').textContent).toBe('Google sign-in was cancelled');
  });
});
