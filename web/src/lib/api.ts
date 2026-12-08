export class HTTPError extends Error {
  constructor(readonly status: number, readonly problem?: string) {
    super(problem ?? `The request failed (HTTP ${status}).`);
  }
}

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (!headers.has('Accept')) headers.set('Accept', 'application/json');
  const response = await fetch(path, { ...init, headers });
  if (!response.ok) {
    let problem: string | undefined;
    try {
      const body: { error?: { message?: unknown } } = await response.json();
      if (typeof body.error?.message === 'string') problem = body.error.message;
    } catch {
      // A proxy can return an error page instead of the API error envelope.
    }
    throw new HTTPError(response.status, problem);
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export function post<T>(path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
}
