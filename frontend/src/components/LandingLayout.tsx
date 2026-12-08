import { Link, Outlet } from 'react-router-dom'
import { APP_NAME } from '../lib/brand'

/** The frame of the front page: a see-through header over the hero and a short footer. */
export function LandingLayout() {
  return (
    <div className="landing">
      <header className="landing-header">
        <div className="landing-header__inner">
          <Link to="/" className="wordmark wordmark--light">
            {APP_NAME}
          </Link>
          <nav aria-label="Main">
            <a href="#how" className="landing-link">
              How it works
            </a>
            <Link to="/projects" className="landing-link landing-link--cta">
              Open demo
            </Link>
          </nav>
        </div>
      </header>
      <main>
        <Outlet />
      </main>
      <footer className="landing-footer">
        <p>
          {APP_NAME} is a hackathon project. Every document and figure in the demo is <strong>synthetic</strong>, made
          for testing.
        </p>
      </footer>
    </div>
  )
}
