// Typed same-origin JSON API helper for mwap frontends.

export class ApiError extends Error {
	readonly status: number;
	readonly payload: unknown;

	constructor(status: number, message: string, payload?: unknown) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
		this.payload = payload;
	}
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
	const headers = new Headers(init.headers);
	if (init.body && !headers.has('Content-Type') && typeof init.body === 'string') {
		headers.set('Content-Type', 'application/json');
	}
	const resp = await fetch(path, {
		...init,
		headers,
		credentials: 'same-origin'
	});
	const text = await resp.text();
	let data: unknown = null;
	if (text) {
		try {
			data = JSON.parse(text);
		} catch {
			data = text;
		}
	}
	if (!resp.ok) {
		const msg =
			typeof data === 'object' && data !== null && 'error' in data
				? String((data as { error: unknown }).error)
				: `HTTP ${resp.status}`;
		throw new ApiError(resp.status, msg, data);
	}
	return data as T;
}

export interface SessionUser {
	id: string;
	email: string;
	display_name: string;
	avatar_url: string;
	role: 'admin' | 'member';
}

export interface MeResponse {
	authenticated: boolean;
	app_slug: string;
	app_name: string;
	dev_login: boolean;
	user?: SessionUser;
}
