import { useState } from 'react'
import { errorText, verifyDocument } from '../api/client'
import type { DocumentRecord } from '../types/api'

interface Props {
  projectId: string
  documents: DocumentRecord[]
  /** Called after the run, so the lists and the reconciliation reload. */
  onDone: () => void
}

/**
 * Confirms several documents in one go. Confirming is a person's statement that the values
 * match the page, so nothing happens until they say they have checked, and a document the
 * program could not classify is never included.
 */
export function ConfirmAll({ projectId, documents, onDone }: Props) {
  const eligible = documents.filter((d) => d.status === 'ready_for_review' && d.docType !== null && d.docType !== 'unknown')
  const [checked, setChecked] = useState(false)
  const [running, setRunning] = useState(false)
  const [failures, setFailures] = useState<string[]>([])

  if (eligible.length === 0 && failures.length === 0) return null

  async function run() {
    setRunning(true)
    const failed: string[] = []
    for (const d of eligible) {
      try {
        await verifyDocument(projectId, d.id)
      } catch (error) {
        failed.push(`${d.originalFilename}: ${errorText(error)}`)
      }
    }
    setFailures(failed)
    setChecked(false)
    setRunning(false)
    onDone()
  }

  return (
    <section className="card confirm-all" aria-labelledby="confirm-all-heading">
      <h2 id="confirm-all-heading">Confirm documents</h2>
      {eligible.length > 0 && (
        <>
          <p>
            {eligible.length} {eligible.length === 1 ? 'document is' : 'documents are'} read and waiting for you. Only
            confirmed documents are reconciled. You can also open each one and confirm it on its review page.
          </p>
          <label className="confirm-all__check">
            <input type="checkbox" checked={checked} disabled={running} onChange={(e) => setChecked(e.target.checked)} />
            <span>
              I have checked these {eligible.length === 1 ? 'document' : 'documents'} against {eligible.length === 1 ? 'its' : 'their'}{' '}
              pages, and the values match.
            </span>
          </label>
          <button type="button" className="button button--primary" disabled={!checked || running} onClick={() => void run()}>
            {running ? 'Confirming…' : `Confirm ${eligible.length} ${eligible.length === 1 ? 'document' : 'documents'}`}
          </button>
        </>
      )}
      {failures.length > 0 && (
        <div role="alert" className="upload__status--bad">
          <p>Some documents could not be confirmed:</p>
          <ul className="plain-list">
            {failures.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}
