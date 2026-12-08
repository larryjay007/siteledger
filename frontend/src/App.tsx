import { ServerStatus } from './components/ServerStatus'
import { APP_NAME, TAGLINE } from './lib/brand'

function App() {
  return (
    <>
      <header className="app-header">
        <div className="container">
          <span className="wordmark">{APP_NAME}</span>
        </div>
      </header>
      <main className="container">
        <h1>Your purchase records, side by side</h1>
        <p className="lede">{TAGLINE}</p>
        <section className="card" aria-labelledby="system-heading">
          <h2 id="system-heading">System</h2>
          <ServerStatus />
        </section>
      </main>
    </>
  )
}

export default App
