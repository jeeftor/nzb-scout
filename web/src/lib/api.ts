export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (!headers.has('Accept')) headers.set('Accept', 'application/json');
  const response = await fetch(path, { ...init, headers });
  if (!response.ok) {
    let message = `The request failed (HTTP ${response.status}).`;
    try {
      const body: { error?: { message?: unknown } } = await response.json();
      if (typeof body.error?.message === 'string') message = body.error.message;
    } catch {
      // A proxy can return an error page instead of the API error envelope.
    }
    throw new Error(message);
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
