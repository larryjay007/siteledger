import { Link, useNavigate } from 'react-router-dom'
import { listProjects } from '../api/client'
import { EmptyState, ErrorBox, Loading } from '../components/LoadState'
import { ProjectForm } from '../components/ProjectForm'
import { formatDate } from '../lib/format'
import { useLoad } from '../lib/useLoad'

/** All projects, and the form to create a new one. */
export function ProjectsPage() {
  const navigate = useNavigate()
  const { load, reload } = useLoad(listProjects, [])

  return (
    <>
      <h1>Projects</h1>
      <p className="lede">Each project keeps its purchase documents together.</p>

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
