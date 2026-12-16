import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import {
  addLineItem,
  deleteLineItem,
  errorText,
  extractDocument,
  getDocument,
  getExtraction,
  getPages,
  getProject,
  setDocumentType,
  setField,
  updateLineItem,
  verifyDocument,
} from '../api/client'
import { FieldsEditor } from '../components/FieldsEditor'
import { LineItemsEditor } from '../components/LineItemsEditor'
import { ErrorBox, Loading } from '../components/LoadState'
import { ReadOnlyNotice } from '../components/ReadOnlyNotice'
import { SourceViewer } from '../components/SourceViewer'
import type { Highlight } from '../components/SourceViewer'
import { DOCUMENT_TYPES, documentStatusLabel } from '../lib/documentLabels'
import { ReadOnlyContext } from '../lib/readOnly'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useLoad } from '../lib/useLoad'
import type { DocumentRecord, DocumentStatus, DocumentType, Extraction, FieldName, LineItemInput, PageText } from '../types/api'

async function fetchAll(projectId: string, documentId: string): Promise<Loaded> {
  const [doc, extraction, pages] = await Promise.all([
    getDocument(projectId, documentId),
    getExtraction(projectId, documentId),
    getPages(projectId, documentId),
  ])
  return { doc, extraction, pages }
}

interface Loaded {
  doc: DocumentRecord
  extraction: Extraction
  pages: PageText[]
}

/**
 * The review screen: the document on one side, what was read from it on the other. A person
 * checks each value against the source, corrects what is wrong, and confirms. Only confirmed
 * documents are used for reconciliation.
 */
export function ReviewPage() {
  const { id = '', docId = '' } = useParams()
  const [actionError, setActionError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [view, setView] = useState<'pdf' | 'text'>('pdf')
  const [highlight, setHighlight] = useState<Highlight | null>(null)

  // The first load goes through useLoad, like every other screen. After that, a fresher copy
  // (after an edit, or while the model is reading) is kept in `latest`, so the screen never
  // flashes back to "loading" and what someone is typing is not lost.
  const initial = useLoad(() => fetchAll(id, docId), [id, docId])
  // Whether the project is the read-only demo. If this cannot be read, the page is treated as editable:
  // the server refuses a change to the demo whatever the page shows, so this only decides the wording.
  const project = useLoad(() => getProject(id), [id])
  const readOnly = project.load.kind === 'ready' && project.load.data.readOnly
  const key = `${id}:${docId}`
  const [latest, setLatest] = useState<{ key: string; data: Loaded } | null>(null)
  const data: Loaded | null = latest !== null && latest.key === key ? latest.data : initial.load.kind === 'ready' ? initial.load.data : null

  useDocumentTitle(data?.doc.originalFilename ?? 'Document')

  const refresh = useCallback(async () => {
    setLatest({ key, data: await fetchAll(id, docId) })
  }, [id, docId, key])

  // While the model is reading the document, check again every few seconds.
  const status = data?.doc.status
  useEffect(() => {
    if (status !== 'processing') return
    const timer = setInterval(() => {
      refresh().catch(() => {
        // A failed check is not shown: the next one tries again.
      })
    }, 3000)
    return () => clearInterval(timer)
  }, [status, refresh])

  /** Runs a change, shows its error in words if it fails, and brings the screen up to date. */
  async function run(action: () => Promise<unknown>): Promise<boolean> {
    setBusy(true)
    setActionError(null)
    try {
      await action()
      await refresh()
      return true
    } catch (error) {
      setActionError(errorText(error))
      return false
    } finally {
      setBusy(false)
    }
  }

  function showSource(page: number, quote: string) {
    setHighlight({ page, quote })
    setView('text')
  }

  return (
    <>
      <p className="breadcrumb">
        <Link to="/projects">Projects</Link> / <Link to={`/projects/${id}`}>Project</Link>
      </p>

      {data === null && initial.load.kind === 'loading' && <Loading>Loading the document…</Loading>}
      {data === null && initial.load.kind === 'error' && (
        <ErrorBox message={initial.load.message} onRetry={initial.load.status === 404 ? undefined : initial.reload} />
      )}
      {data !== null && (
        <ReadOnlyContext.Provider value={readOnly}>
          <h1 className="review-title">{data.doc.originalFilename}</h1>
          {readOnly && <ReadOnlyNotice projectId={id} />}
          <StatusBar doc={data.doc} extraction={data.extraction} busy={busy || readOnly} onRetry={() => void run(() => extractDocument(id, docId))} />
          {actionError !== null && (
            <p className="form-error" role="alert">
              {actionError}
            </p>
          )}

          <div className="review">
            <SourceViewer projectId={id} documentId={docId} pages={data.pages} mimeType={data.doc.mimeType} highlight={highlight} view={view} onViewChange={setView} />

            <div className="review__values">
              <section className="card" aria-labelledby="type-heading">
                <h2 id="type-heading">Document type</h2>
                <select
                  aria-label="Document type"
                  value={data.doc.docType !== null && data.doc.docType !== 'unknown' ? data.doc.docType : ''}
                  disabled={busy || readOnly}
                  onChange={(e) => void run(() => setDocumentType(id, docId, e.target.value as DocumentType))}
                >
                  <option value="" disabled>
                    Choose the type…
                  </option>
                  {DOCUMENT_TYPES.map((t) => (
                    <option key={t.value} value={t.value}>
                      {t.label}
                    </option>
                  ))}
                </select>
              </section>

              {data.extraction.run !== null && data.extraction.run.warnings.length > 0 && (
                <section className="card card--warning" aria-labelledby="warnings-heading">
                  <h2 id="warnings-heading">Please check</h2>
                  <ul>
                    {data.extraction.run.warnings.map((w) => (
                      <li key={w}>{w}</li>
                    ))}
                  </ul>
                </section>
              )}

              <section className="card" aria-labelledby="fields-heading">
                <h2 id="fields-heading">Details</h2>
                <FieldsEditor
                  fields={data.extraction.fields}
                  busy={busy}
                  onSave={(name: FieldName, value: string) => run(() => setField(id, docId, name, value))}
                  onShowSource={showSource}
                />
              </section>

              <section className="card" aria-labelledby="items-heading">
                <h2 id="items-heading">Materials</h2>
                <LineItemsEditor
                  items={data.extraction.lineItems}
                  busy={busy}
                  onSave={(itemId: string, input: LineItemInput) => run(() => updateLineItem(id, docId, itemId, input))}
                  onAdd={(input: LineItemInput) => run(() => addLineItem(id, docId, input))}
                  onRemove={(itemId: string) => void run(() => deleteLineItem(id, docId, itemId))}
                  onShowSource={showSource}
                />
              </section>

              <section className="card confirm" aria-labelledby="confirm-heading">
                <h2 id="confirm-heading">Confirm</h2>
                {readOnly ? (
                  <p className="confirm__done">
                    {data.doc.status === 'verified' ? 'This document is confirmed.' : 'This document is not confirmed yet.'} Confirming is done in
                    your own copy of the demo.
                  </p>
                ) : data.doc.status === 'verified' ? (
                  <p className="confirm__done">You confirmed this document. If you change anything, it needs confirming again.</p>
                ) : (
                  <>
                    <p>Confirm when the values above match the document. Only confirmed documents are compared with each other.</p>
                    <button
                      type="button"
                      className="button button--primary"
                      disabled={busy || data.doc.docType === null || data.doc.docType === 'unknown'}
                      onClick={() => void run(() => verifyDocument(id, docId))}
                    >
                      Confirm this document
                    </button>
                    {(data.doc.docType === null || data.doc.docType === 'unknown') && <p className="muted">Choose the document type first.</p>}
                  </>
                )}
              </section>
            </div>
          </div>
        </ReadOnlyContext.Provider>
      )}
    </>
  )
}

interface StatusBarProps {
  doc: DocumentRecord
  extraction: Extraction
  busy: boolean
  onRetry: () => void
}

function StatusBar({ doc, extraction, busy, onRetry }: StatusBarProps) {
  const waitingForSetup = doc.status === 'uploaded' && extraction.run === null && doc.pageCount !== null
  return (
    <div className={`status-bar status-bar--${doc.status}`} role="status">
      <strong>{documentStatusLabel(doc.status)}</strong>
      {doc.status !== 'failed' && <StatusTrail status={doc.status} />}
      {doc.status === 'processing' && <span> The document is being read. This page updates by itself.</span>}
      {doc.status === 'failed' && doc.statusMessage !== '' && <span> {doc.statusMessage}</span>}
      {waitingForSetup && <span> Automatic reading is not switched on, so enter the values from the document by hand.</span>}
      {(doc.status === 'failed' || waitingForSetup) && doc.pageCount !== null && !waitingForSetup && (
        <button type="button" className="button button--secondary button--small" disabled={busy} onClick={onRetry}>
          Try reading again
        </button>
      )}
    </div>
  )
}

const TRAIL_STEPS = ['Uploaded', 'Read', 'Confirmed by you'] as const

/**
 * Where the document is on its way: uploaded, read, confirmed by a person. The step that is
 * waiting on something pulses; finished steps show a tick. It only restates the status shown
 * beside it, it adds no information of its own.
 */
function StatusTrail({ status }: { status: DocumentStatus }) {
  // How many steps are finished, and which step (if any) is the one in progress or waiting.
  const done = status === 'verified' ? 3 : status === 'ready_for_review' ? 2 : 1
  const active = status === 'verified' ? -1 : status === 'processing' ? 1 : status === 'ready_for_review' ? 2 : 1
  return (
    <ol className="trail" aria-label="Progress">
      {TRAIL_STEPS.map((label, i) => (
        <li key={label} className={`trail__step${i < done ? ' trail__step--done' : ''}${i === active ? ' trail__step--active' : ''}`}>
          <span className="trail__dot" aria-hidden="true">
            {i < done ? (
              <svg viewBox="0 0 12 12" width="10" height="10">
                <path d="M2 6.5 5 9.5 10 3" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            ) : null}
          </span>
          {label}
        </li>
      ))}
    </ol>
  )
}
