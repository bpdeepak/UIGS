// Same-origin paths only: next.config rewrites them to the Go services, so session cookies stay first-party.

export class UnauthorizedError extends Error {
  constructor() {
    super('Your session has ended. Please sign in again.');
    this.name = 'UnauthorizedError';
  }
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

// Concurrent 401s share one refresh: the refresh token rotates, so a second refresh would be reuse.
let refreshing: Promise<boolean> | null = null;

function refreshSession(): Promise<boolean> {
  refreshing ??= send('/api/v1/auth/refresh', { method: 'POST' })
    .then((res) => {
      // Only a refusal ends the session; a sleeping or failing server must not sign anyone out.
      if (!res.ok && res.status !== 401) throw new ApiError('The server is not responding. Try again shortly.', res.status);
      return res.ok;
    })
    .finally(() => {
      refreshing = null;
    });
  return refreshing;
}

/** fetch rejects with browser-specific wording ("Failed to fetch") when the network is down. */
function send(path: string, init?: RequestInit): Promise<Response> {
  return fetch(path, init).catch((cause) => {
    throw new Error('The connection failed. Check your network and try again.', { cause });
  });
}

/** fetch that renews an expired access token once, then gives up with UnauthorizedError. */
export async function apiFetch(path: string, init?: RequestInit): Promise<Response> {
  let res = await send(path, init);
  if (res.status === 401 && (await refreshSession())) {
    res = await send(path, init);
  }
  if (res.status === 401) {
    throw new UnauthorizedError();
  }
  return res;
}

export async function postJSON<T>(
  path: string,
  body?: unknown,
  headers?: HeadersInit,
  signal?: AbortSignal,
): Promise<T> {
  const res = await apiFetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  });
  return readJSON<T>(res);
}

/** For endpoints that work without a session, where a 401 is an answer and not an expired session. */
export async function publicJSON<T>(path: string, body?: unknown): Promise<T> {
  const init = body === undefined ? undefined : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
  return readJSON<T>(await send(path, init));
}

export async function getJSON<T>(path: string): Promise<T> {
  return readJSON<T>(await apiFetch(path));
}

async function readJSON<T>(res: Response): Promise<T> {
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new ApiError(data.message || 'The server is not responding. Try again shortly.', res.status, data.error);
  }
  return data as T;
}
