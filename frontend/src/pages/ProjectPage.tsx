import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { getProject, listDocuments } from '../api/client'
import { ConfirmAll } from '../components/ConfirmAll'
import { DashboardSection } from '../components/DashboardSection'
import { DocumentList } from '../components/DocumentList'
import { DocumentUpload } from '../components/DocumentUpload'
import { EmptyState, ErrorBox, Loading } from '../components/LoadState'
import { PurchasesSection } from '../components/PurchasesSection'
import { ReadOnlyNotice } from '../components/ReadOnlyNotice'
import { ReconciliationSection } from '../components/ReconciliationSection'
import { formatDate } from '../lib/format'
import { ReadOnlyContext } from '../lib/readOnly'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useLoad } from '../lib/useLoad'
import type { DocumentRecord } from '../types/api'

/** One project's workspace. */
export function ProjectPage() {
  const { id = '' } = useParams()
  const { load, reload } = useLoad(() => getProject(id), [id])
  const docs = useLoad(() => listDocuments(id), [id])
  useDocumentTitle(load.kind === 'ready' ? load.data.name : 'Project')
  // While the model is reading a document, check again every few seconds so the list follows.
  const reading = docs.load.kind === 'ready' && docs.load.data.some((d) => d.status === 'processing')
  const refreshDocs = docs.refresh
  useEffect(() => {
    if (!reading) return
    const timer = setInterval(refreshDocs, 3000)
    return () => clearInterval(timer)
  }, [reading, refreshDocs])
  // Counts decisions about which purchase a document belongs to; the reconciliation reloads on each.
  const [groupingChanges, setGroupingChanges] = useState(0)
  // Counts a person's status decisions on findings; only the dashboard needs to reload for those.
  const [statusChanges, setStatusChanges] = useState(0)

  return (
    <>
      <p className="breadcrumb">
        <Link to="/projects">Projects</Link>
      </p>

      {load.kind === 'loading' && <Loading>Loading the project…</Loading>}
      {load.kind === 'error' && (
        <ErrorBox message={load.message} onRetry={load.status === 404 ? undefined : reload} />
      )}
      {load.kind === 'ready' && (
        <ReadOnlyContext.Provider value={load.data.readOnly}>
          <h1>{load.data.name}</h1>
          {load.data.description && <p className="lede">{load.data.description}</p>}
          <p className="meta">Created {formatDate(load.data.createdAt)}</p>
          {load.data.readOnly && <ReadOnlyNotice projectId={load.data.id} />}

          {docs.load.kind === 'ready' && docs.load.data.length > 0 && (
            <DashboardSection projectId={load.data.id} version={`${documentsSignature(docs.load.data)}#${groupingChanges}#${statusChanges}`} />
          )}

          <section className="card" aria-labelledby="documents-heading">
            <h2 id="documents-heading">Documents</h2>
            {!load.data.readOnly && <DocumentUpload projectId={load.data.id} onUploaded={docs.reload} />}

            {docs.load.kind === 'loading' && <Loading>Loading the documents…</Loading>}
            {docs.load.kind === 'error' && <ErrorBox message={docs.load.message} onRetry={docs.reload} />}
            {docs.load.kind === 'ready' &&
              (docs.load.data.length === 0 ? (
                <EmptyState>
                  <p>No documents yet.</p>
                  <p>Upload the purchase order, delivery note, receiving report and invoice for a purchase to begin.</p>
                </EmptyState>
              ) : (
                <DocumentList documents={docs.load.data} />
              ))}
          </section>

          {docs.load.kind === 'ready' && docs.load.data.length > 0 && (
            <PurchasesSection
              projectId={load.data.id}
              documents={docs.load.data}
              onChanged={() => setGroupingChanges((n) => n + 1)}
            />
          )}

          {docs.load.kind === 'ready' && !load.data.readOnly && (
            <ConfirmAll projectId={load.data.id} documents={docs.load.data} onDone={docs.reload} />
          )}

          {docs.load.kind === 'ready' && docs.load.data.length > 0 && (
            <ReconciliationSection
              projectId={load.data.id}
              version={`${documentsSignature(docs.load.data)}#${groupingChanges}`}
              onStatusChanged={() => setStatusChanges((n) => n + 1)}
            />
          )}
        </ReadOnlyContext.Provider>
      )}
    </>
  )
}

/** Changes when a document is added, finishes being read, is re-typed or confirmed. */
function documentsSignature(documents: DocumentRecord[]): string {
  return documents.map((d) => `${d.id}:${d.status}:${d.docType ?? ''}`).join('|')
}
