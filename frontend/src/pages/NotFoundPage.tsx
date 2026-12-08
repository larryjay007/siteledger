import { Link } from 'react-router-dom'
import { useDocumentTitle } from '../lib/useDocumentTitle'

/** Shown for any address the app does not know. */
export function NotFoundPage() {
  useDocumentTitle('Page not found')
  return (
    <>
      <h1>Page not found</h1>
      <p className="lede">That address does not lead anywhere.</p>
      <p>
        <Link to="/projects">Go to your projects</Link>
      </p>
    </>
  )
}
