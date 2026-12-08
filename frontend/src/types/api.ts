// Shapes of the JSON the Go API returns. Keep these in step with the backend
// (backend/internal/store and backend/internal/httpapi).

export interface Health {
  status: string
  service: string
  /** Present only when the API has a database configured. */
  database?: string
}

export interface Project {
  id: string
  name: string
  description: string
  createdAt: string
  updatedAt: string
}

export interface ProjectList {
  projects: Project[]
}

/** What the API accepts when creating a project. */
export interface NewProject {
  name: string
  description: string
}

export type DocumentStatus = 'uploaded' | 'processing' | 'ready_for_review' | 'verified' | 'failed'

export type DocumentType = 'purchase_order' | 'delivery_note' | 'receiving_report' | 'invoice' | 'unknown'

/**
 * One uploaded file. Fields later stages fill in are null until then: null means "not known
 * yet", never a guess.
 */
export interface DocumentRecord {
  id: string
  projectId: string
  originalFilename: string
  sha256: string
  sizeBytes: number
  mimeType: string
  pageCount: number | null
  docType: DocumentType | null
  status: DocumentStatus
  statusMessage: string
  /** The id of an earlier identical file in the same project, if there is one. */
  duplicateOf: string | null
  uploadedAt: string
}

export interface DocumentList {
  documents: DocumentRecord[]
}
