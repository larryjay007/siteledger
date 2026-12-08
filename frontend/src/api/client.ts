import type { Health } from '../types/api'

const UNREACHABLE = 'Cannot reach the server. Check that it is running.'

/** An error from the API, with the HTTP status (0 when the server could not be reached). */
export class ApiError extends Error {
  readonly status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

/**
 * Calls the API and returns the parsed JSON.
 *
 * Every request goes through here so that failures look the same everywhere, and so the
 * messages shown to people are written in plain language, not as raw network errors.
 */
async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, init)
  } catch {
    throw new ApiError(UNREACHABLE, 0)
  }
  if (!response.ok) {
    // 502, 503 and 504 come from a gateway or proxy that could not reach the real
    // server behind it. To the person using the app that is the same as "server is down".
    if (response.status === 502 || response.status === 503 || response.status === 504) {
      throw new ApiError(UNREACHABLE, response.status)
    }
    throw new ApiError(`The server answered with an error (${response.status}).`, response.status)
  }
  return (await response.json()) as T
}

export function getHealth(): Promise<Health> {
  return request<Health>('/api/health')
}
