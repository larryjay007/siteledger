/**
 * Where the API lives.
 *
 * In development, and when the server also serves these pages, the API is on the same address, so paths
 * stay relative ("/api/..."). When the pages are hosted separately (for example on Vercel), set
 * VITE_API_URL at BUILD time to the API's address (https://something.onrender.com) and every call goes there.
 * The value is public (it ends up in the JavaScript), so it must never be a secret.
 */
export function cleanBase(value: unknown): string {
  if (typeof value !== 'string') return ''
  const trimmed = value.trim().replace(/\/+$/, '')
  return /^https?:\/\/[^\s/]+/.test(trimmed) ? trimmed : ''
}

export const API_BASE = cleanBase(import.meta.env.VITE_API_URL)

/** True when the API is on another address, which on a free host may be asleep. */
export const API_IS_REMOTE = API_BASE !== ''

/** Turns "/api/..." into the full address the browser should call. */
export function apiUrl(path: string): string {
  return API_BASE + path
}
