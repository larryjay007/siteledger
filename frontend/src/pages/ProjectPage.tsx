import { Link, useParams } from 'react-router-dom'
import { getProject } from '../api/client'
import { EmptyState, ErrorBox, Loading } from '../components/LoadState'
import { formatDate } from '../lib/format'
import { useLoad } from '../lib/useLoad'

/** One project's workspace. */
export function ProjectPage() {
  const { id = '' } = useParams()
  const { load, reload } = useLoad(() => getProject(id), [id])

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
        <>
          <h1>{load.data.name}</h1>
          {load.data.description && <p className="lede">{load.data.description}</p>}
          <p className="meta">Created {formatDate(load.data.createdAt)}</p>

          <section className="card" aria-labelledby="documents-heading">
            <h2 id="documents-heading">Documents</h2>
            <EmptyState>
              <p>No documents yet.</p>
              <p>Uploading purchase orders, dispatch notes, receiving reports and invoices comes next.</p>
            </EmptyState>
          </section>
        </>
      )}
    </>
  )
}
