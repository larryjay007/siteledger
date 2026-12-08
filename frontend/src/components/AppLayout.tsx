import { Link, Outlet } from 'react-router-dom'
import { APP_NAME } from '../lib/brand'
import { ServerStatus } from './ServerStatus'
import { WakeNotice } from './WakeNotice'

/** The frame around every screen: the header with navigation, the page, and a status footer. */
export function AppLayout() {
  return (
    <>
      <header className="app-header">
        <div className="container app-header__inner">
          <Link to="/projects" className="wordmark">
            {APP_NAME}
          </Link>
          <nav aria-label="Main">
            <Link to="/projects" className="nav-link">
              Projects
            </Link>
          </nav>
        </div>
      </header>
      <WakeNotice />
      <main className="container">
        <Outlet />
      </main>
      <footer className="container app-footer">
        <ServerStatus />
      </footer>
    </>
  )
}
