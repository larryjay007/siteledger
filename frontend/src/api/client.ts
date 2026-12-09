import type {
  Dashboard,
  DiscrepancyDetail,
  DiscrepancyStatus,
  DocumentList,
  DocumentRecord,
  DocumentType,
  Extraction,
  Health,
  Investigation,
  InvestigationList,
  LineItemInput,
  Matches,
  NewProject,
  PageText,
  Project,
  PurchaseReconciliation,
  Reconciliation,
  ProjectList,
} from '../types/api'
import { API_IS_REMOTE, apiUrl } from './base'
import { beginWaiting, endWaiting } from './wake'

const UNREACHABLE = API_IS_REMOTE
  ? 'Cannot reach the server. If it has been idle it may still be waking up: wait a minute and try again.'
  : 'Cannot reach the server. Check that it is running.'

/** A hosted free server can take about a minute to wake up: reads are retried for up to this long. */
const WAKE_ATTEMPTS = 14
const WAKE_PAUSE_MS = 5000
const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))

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
  // Only reads are repeated: repeating a write could save it twice. Without a remote host there is
  // nothing to wake, so nothing is repeated.
  const isRead = (init?.method ?? 'GET') === 'GET'
  const attempts = API_IS_REMOTE && isRead ? WAKE_ATTEMPTS : 1
  let waiting = false
  try {
    for (let attempt = 1; ; attempt++) {
      let response: Response | undefined
      try {
        response = await fetch(apiUrl(path), init)
      } catch {
        response = undefined
      }
      // No answer, or 502/503/504 from the host's front door, means the server is not up (yet).
      if (response === undefined || response.status === 502 || response.status === 503 || response.status === 504) {
        if (attempt < attempts) {
          if (!waiting) {
            waiting = true
            beginWaiting()
          }
          await sleep(WAKE_PAUSE_MS)
          continue
        }
        throw new ApiError(UNREACHABLE, response?.status ?? 0)
      }
      if (!response.ok) {
        throw new ApiError(await errorMessage(response), response.status)
      }
      return (await response.json()) as T
    }
  } finally {
    if (waiting) endWaiting()
  }
}

/** The message to show for anything that went wrong. */
export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : 'Something went wrong.'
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

/** Makes an editable copy of the read-only demo. No model is called: readings and corrections are copied. */
export function copyProject(id: string): Promise<Project> {
  return sendJSON<Project>('POST', `/api/projects/${encodeURIComponent(id)}/copy`)
}

export async function listDocuments(projectId: string): Promise<DocumentRecord[]> {
  const list = await request<DocumentList>(`/api/projects/${encodeURIComponent(projectId)}/documents`)
  return list.documents
}

/** Where the original PDF can be opened. */
export function documentFileUrl(projectId: string, documentId: string): string {
  return apiUrl(`/api/projects/${encodeURIComponent(projectId)}/documents/${encodeURIComponent(documentId)}/file`)
}

/**
 * Uploads one PDF and reports progress as a number from 0 to 1.
 *
 * This uses XMLHttpRequest rather than fetch because fetch cannot report how much of an
 * upload has been sent, and a progress bar matters when a scan takes a while on a slow
 * connection.
 */
export function uploadDocument(
  projectId: string,
  file: File,
  onProgress: (fraction: number) => void,
): Promise<DocumentRecord> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', apiUrl(`/api/projects/${encodeURIComponent(projectId)}/documents`))
    xhr.responseType = 'json'

    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && event.total > 0) onProgress(event.loaded / event.total)
    }
    xhr.onerror = () => reject(new ApiError(UNREACHABLE, 0))
    xhr.onabort = () => reject(new ApiError('The upload was cancelled.', 0))
    xhr.onload = () => {
      const body: unknown = xhr.response
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(body as DocumentRecord)
        return
      }
      if (xhr.status === 502 || xhr.status === 503 || xhr.status === 504) {
        reject(new ApiError(UNREACHABLE, xhr.status))
        return
      }
      const message =
        typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string'
          ? body.error
          : `The server answered with an error (${xhr.status}).`
      reject(new ApiError(message, xhr.status))
    }

    const form = new FormData()
    form.append('file', file)
    xhr.send(form)
  })
}

function documentPath(projectId: string, documentId: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/documents/${encodeURIComponent(documentId)}`
}

function sendJSON<T>(method: string, path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

export function getDocument(projectId: string, documentId: string): Promise<DocumentRecord> {
  return request<DocumentRecord>(documentPath(projectId, documentId))
}

export function getExtraction(projectId: string, documentId: string): Promise<Extraction> {
  return request<Extraction>(`${documentPath(projectId, documentId)}/extraction`)
}

export async function getPages(projectId: string, documentId: string): Promise<PageText[]> {
  const body = await request<{ pages: PageText[] }>(`${documentPath(projectId, documentId)}/pages`)
  return body.pages
}

/** Sets a header value. An empty value removes it. Returns the document's values as they now stand. */
export function setField(projectId: string, documentId: string, name: string, value: string): Promise<Extraction> {
  return sendJSON('PUT', `${documentPath(projectId, documentId)}/fields/${encodeURIComponent(name)}`, { value })
}

export function updateLineItem(projectId: string, documentId: string, itemId: string, input: LineItemInput): Promise<Extraction> {
  return sendJSON('PUT', `${documentPath(projectId, documentId)}/line-items/${encodeURIComponent(itemId)}`, input)
}

export function addLineItem(projectId: string, documentId: string, input: LineItemInput): Promise<Extraction> {
  return sendJSON('POST', `${documentPath(projectId, documentId)}/line-items`, input)
}

export function deleteLineItem(projectId: string, documentId: string, itemId: string): Promise<Extraction> {
  return sendJSON('DELETE', `${documentPath(projectId, documentId)}/line-items/${encodeURIComponent(itemId)}`)
}

export function setDocumentType(projectId: string, documentId: string, docType: DocumentType): Promise<DocumentRecord> {
  return sendJSON('PUT', `${documentPath(projectId, documentId)}/type`, { docType })
}

export function verifyDocument(projectId: string, documentId: string): Promise<DocumentRecord> {
  return sendJSON('POST', `${documentPath(projectId, documentId)}/verify`)
}

/** Asks for the document to be read (again) by the model. */
export function extractDocument(projectId: string, documentId: string): Promise<DocumentRecord> {
  return sendJSON('POST', `${documentPath(projectId, documentId)}/extract`)
}

function matchesPath(projectId: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/matches`
}

/** Which documents belong together, and which need a person's decision. */
export function getMatches(projectId: string): Promise<Matches> {
  return request<Matches>(matchesPath(projectId))
}

/** Say whether a document belongs to a suggested purchase. Returns the new picture. */
export function decideMatch(
  projectId: string,
  documentId: string,
  transactionKey: string,
  decision: 'confirmed' | 'rejected',
): Promise<Matches> {
  return sendJSON<Matches>('PUT', `${matchesPath(projectId)}/decisions`, { documentId, transactionKey, decision })
}

/** Take a decision back, so the document is suggested again. */
export function undoMatchDecision(projectId: string, documentId: string, transactionKey: string): Promise<Matches> {
  const query = `?documentId=${encodeURIComponent(documentId)}&transactionKey=${encodeURIComponent(transactionKey)}`
  return request<Matches>(`${matchesPath(projectId)}/decisions${query}`, { method: 'DELETE' })
}

/** For each purchase: the four totals per material, what needs review, and what is still due. */
export function getReconciliation(projectId: string): Promise<Reconciliation> {
  return request<Reconciliation>(`/api/projects/${encodeURIComponent(projectId)}/reconciliation`)
}

function discrepancyPath(projectId: string, id: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/discrepancies/${encodeURIComponent(id)}`
}

/** One discrepancy with its history, oldest first. */
export function getDiscrepancy(projectId: string, id: string): Promise<DiscrepancyDetail> {
  return request<DiscrepancyDetail>(discrepancyPath(projectId, id))
}

/** Record what a person decided about a discrepancy. The note is optional. */
export function setDiscrepancyStatus(projectId: string, id: string, status: DiscrepancyStatus, note: string): Promise<DiscrepancyDetail> {
  return sendJSON<DiscrepancyDetail>('PUT', `${discrepancyPath(projectId, id)}/status`, { status, note })
}

/** Add a note to a discrepancy's history without changing its status. */
export function addDiscrepancyNote(projectId: string, id: string, note: string): Promise<DiscrepancyDetail> {
  return sendJSON<DiscrepancyDetail>('POST', `${discrepancyPath(projectId, id)}/notes`, { note })
}

/** Counts for the project, worked out from the stored records each time. */
export function getDashboard(projectId: string): Promise<Dashboard> {
  return request<Dashboard>(`/api/projects/${encodeURIComponent(projectId)}/dashboard`)
}

/** The four quantities of the front page's "try it". An empty string means "no such document". */
export interface PlaygroundInput {
  ordered: string
  dispatched: string
  received: string
  invoiced: string
  /** Date (YYYY-MM-DD) the dispatch note promises the rest, or empty. */
  scheduled: string
}

/** Runs the real reconciliation engine on made-up documents. Nothing is saved. */
export function getPlayground(input: PlaygroundInput): Promise<PurchaseReconciliation> {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(input)) {
    if (value !== '') params.set(key, value)
  }
  return request<PurchaseReconciliation>(`/api/playground/reconcile?${params.toString()}`)
}

function investigationsPath(projectId: string, discrepancyId: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/discrepancies/${encodeURIComponent(discrepancyId)}/investigations`
}

/** The investigations of one finding, newest first, and whether this server can start one. */
export function listInvestigations(projectId: string, discrepancyId: string): Promise<InvestigationList> {
  return request<InvestigationList>(investigationsPath(projectId, discrepancyId))
}

/** Starts an investigation. It runs on the server; the answer is the new, still-running investigation. */
export function startInvestigation(projectId: string, discrepancyId: string): Promise<Investigation> {
  return sendJSON<Investigation>('POST', investigationsPath(projectId, discrepancyId))
}

/** One investigation, with the steps it has taken so far while it runs. */
export function getInvestigation(projectId: string, investigationId: string): Promise<Investigation> {
  return request<Investigation>(`/api/projects/${encodeURIComponent(projectId)}/investigations/${encodeURIComponent(investigationId)}`)
}
