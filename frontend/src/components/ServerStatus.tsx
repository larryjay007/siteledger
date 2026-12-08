import { useEffect, useState } from 'react'
import { getHealth } from '../api/client'

// A discriminated union: each state carries only the data that makes sense for it, so
// the compiler stops us reading a message that does not exist yet.
type State =
  | { kind: 'loading' }
  | { kind: 'ready'; service: string }
  | { kind: 'error'; message: string }

/** Shows whether the SiteLedger server is reachable. */
export function ServerStatus() {
  const [state, setState] = useState<State>({ kind: 'loading' })

  useEffect(() => {
    // If the component is removed before the answer arrives, ignore the answer.
    let cancelled = false
    const check = () =>
      getHealth()
        .then((health) => {
          if (!cancelled) setState({ kind: 'ready', service: health.service })
        })
        .catch((error: unknown) => {
          if (!cancelled) {
            const message = error instanceof Error ? error.message : 'Something went wrong.'
            setState({ kind: 'error', message })
          }
        })
    void check()
    // Check again now and then, so the footer notices when the server goes away or comes back.
    const timer = setInterval(() => void check(), 60_000)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [])

  // The status is written as words as well as a colour, so it does not rely on colour alone.
  return (
    <p className={`status status--${state.kind}`} role="status">
      {state.kind === 'loading' && 'Checking the server…'}
      {state.kind === 'ready' && `Server connected (${state.service})`}
      {state.kind === 'error' && state.message}
    </p>
  )
}
