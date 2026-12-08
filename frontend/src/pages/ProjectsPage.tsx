import { Link, useNavigate } from 'react-router-dom'
import { listProjects } from '../api/client'
import { EmptyState, ErrorBox, Loading } from '../components/LoadState'
import { ProjectForm } from '../components/ProjectForm'
import { formatDate } from '../lib/format'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useLoad } from '../lib/useLoad'

/** All projects, and the form to create a new one. */
export function ProjectsPage() {
  const navigate = useNavigate()
  useDocumentTitle('Projects')
  const { load, reload } = useLoad(listProjects, [])

  return (
    <>
      <h1>Projects</h1>
      <p className="lede">Each project keeps its purchase documents together.</p>

      <section className="card how" aria-labelledby="how-heading">
        <h2 id="how-heading">How SiteLedger works</h2>
        <ol className="how__steps">
          <li>
            <strong>Upload</strong> the purchase order, delivery note, receiving report and invoice for a purchase.
          </li>
          <li>
            <strong>Check</strong> what was read. Every value shows the page and the text it came from. Fix anything that is wrong.
          </li>
          <li>
            <strong>Confirm</strong> each document. Only documents you confirm are compared.
          </li>
          <li>
            <strong>Review</strong> what differs: ordered against delivered, received and invoiced. A difference means “needs review”, never blame.
          </li>
        </ol>
      </section>

      <div className="two-column">
        <section aria-labelledby="projects-heading">
          <h2 id="projects-heading">Your projects</h2>
          {load.kind === 'loading' && <Loading>Loading your projects…</Loading>}
          {load.kind === 'error' && <ErrorBox message={load.message} onRetry={reload} />}
          {load.kind === 'ready' && load.data.length === 0 && (
            <EmptyState>
              <p>No projects yet.</p>
              <p>Create your first project to start comparing purchase records.</p>
            </EmptyState>
          )}
          {load.kind === 'ready' && load.data.length > 0 && (
            <ul className="project-list">
              {load.data.map((project) => (
                <li key={project.id}>
                  <Link to={`/projects/${project.id}`} className="project-card">
                    <span className="project-card__name">{project.name}</span>
                    {project.description && <span className="project-card__description">{project.description}</span>}
                    <span className="project-card__meta">Created {formatDate(project.createdAt)}</span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </section>

        <section className="card" aria-labelledby="new-project-heading">
          <h2 id="new-project-heading">New project</h2>
          <ProjectForm onCreated={(project) => navigate(`/projects/${project.id}`)} />
        </section>
      </div>
    </>
  )
}
