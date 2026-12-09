import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { copyProject, errorText } from '../api/client'

/**
 * Shown on the shared demo. It cannot be changed, so that every visitor finds it as the first one
 * did. A copy is the visitor's own: they can correct a value, confirm and record decisions in it.
 */
export function ReadOnlyNotice({ projectId }: { projectId: string }) {
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')

  async function makeCopy() {
    setBusy(true)
    setProblem('')
    try {
      const copy = await copyProject(projectId)
      navigate(`/projects/${copy.id}`)
    } catch (error) {
      setProblem(errorText(error))
      setBusy(false)
    }
  }

  return (
    <section className="notice notice--demo" aria-labelledby="demo-notice-heading">
      <div>
        <h2 id="demo-notice-heading">This is the shared demo: look, but it cannot be changed</h2>
        <p>
          Everyone who opens the demo sees the same thing, so it is locked. To correct a value, confirm a document or record a decision,
          make your own copy. It takes a few seconds, uses no reading quota, and the demo is not affected.
        </p>
        {problem !== '' && (
          <p role="alert" className="upload__status--bad">
            {problem}
          </p>
        )}
      </div>
      <button type="button" className="button button--primary" disabled={busy} onClick={() => void makeCopy()}>
        {busy ? 'Making your copy…' : 'Make my own copy'}
      </button>
    </section>
  )
}
