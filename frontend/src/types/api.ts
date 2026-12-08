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
