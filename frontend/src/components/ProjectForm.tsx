import { useState } from 'react'
import type { FormEvent } from 'react'
import { createProject } from '../api/client'
import type { Project } from '../types/api'

const MAX_NAME = 120
const MAX_DESCRIPTION = 2000

interface ProjectFormProps {
  /** Called with the new project once the server has saved it. */
  onCreated: (project: Project) => void
}

/** The "new project" form. */
export function ProjectForm({ onCreated }: ProjectFormProps) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    // Without this the browser would reload the whole page to submit the form.
    event.preventDefault()
    setError(null)

    // Checked here for a quick answer. The server checks again: this is a convenience,
    // not the safeguard.
    if (name.trim() === '') {
      setError('Give the project a name.')
      return
    }

    setSaving(true)
    try {
      const project = await createProject({ name: name.trim(), description: description.trim() })
      onCreated(project)
    } catch (caught: unknown) {
      setError(caught instanceof Error ? caught.message : 'Something went wrong. Please try again.')
      setSaving(false)
    }
  }

  return (
    <form onSubmit={handleSubmit} noValidate>
      <div className="field">
        <label htmlFor="project-name">Project name</label>
        <input
          id="project-name"
          type="text"
          value={name}
          maxLength={MAX_NAME}
          onChange={(event) => setName(event.target.value)}
          aria-describedby={error ? 'project-form-error' : undefined}
          aria-invalid={error !== null && name.trim() === ''}
          autoComplete="off"
          placeholder="For example: Lekki Phase 2"
        />
      </div>
      <div className="field">
        <label htmlFor="project-description">
          Description <span className="optional">(optional)</span>
        </label>
        <textarea
          id="project-description"
          value={description}
          maxLength={MAX_DESCRIPTION}
          rows={3}
          onChange={(event) => setDescription(event.target.value)}
          placeholder="A line or two about the site or the contract"
        />
      </div>
      {error && (
        <p id="project-form-error" className="form-error" role="alert">
          {error}
        </p>
      )}
      <button type="submit" className="button button--primary" disabled={saving}>
        {saving ? 'Creating…' : 'Create project'}
      </button>
    </form>
  )
}
