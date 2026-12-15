/** The sign-in page, remembering where the visitor was going. */
export function signInPath(): string {
  return `/login?next=${encodeURIComponent(window.location.pathname)}`;
}

/**
 * Only dashboard pages: an open redirect would let a crafted link send people to
 * another site after sign-in. Any depth of dashboard page is kept, so a deep link
 * survives a session that expired.
 */
export function safeReturnPath(next: unknown): string {
  return typeof next === 'string' && /^\/dashboard(\/[a-z-]+)*$/.test(next) ? next : '/dashboard';
}
