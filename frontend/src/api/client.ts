import type { Health, NewProject, Project, ProjectList } from '../types/api'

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
 * The API sends its own plain-language message as {"error": "..."}; when it does, that
 * message is used as it is.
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
    throw new ApiError(await errorMessage(response), response.status)
  }
  return (await response.json()) as T
}

/** Reads the API's {"error": "..."} message, or falls back to a generic one. */
async function errorMessage(response: Response): Promise<string> {
  try {
    const body: unknown = await response.json()
    if (typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string') {
      return body.error
    }
  } catch {
    // The body was not JSON. Use the generic message below.
  }
  return `The server answered with an error (${response.status}).`
}

export function getHealth(): Promise<Health> {
  return request<Health>('/api/health')
}

export async function listProjects(): Promise<Project[]> {
  const list = await request<ProjectList>('/api/projects')
  return list.projects
}

export function getProject(id: string): Promise<Project> {
  return request<Project>(`/api/projects/${encodeURIComponent(id)}`)
}

export function createProject(input: NewProject): Promise<Project> {
  return request<Project>('/api/projects', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  })
}
