import { useCallback, useEffect, useState } from 'react'

/** The three things a screen can be showing while it waits for data. */
export type Load<T> =
  | { kind: 'loading' }
  | { kind: 'ready'; data: T }
  | { kind: 'error'; message: string; status: number }

type Finished<T> = Exclude<Load<T>, { kind: 'loading' }>

/**
 * Runs an async function when the component appears (and again when its inputs change)
 * and tracks its progress, so every screen handles loading, success and failure the same way.
 *
 * `reload` runs it again, for a "Try again" button.
 *
 * How it avoids showing stale data: every result is stored together with a "token" that
 * names the request it answers (the inputs plus the attempt number). If the stored token is
 * not the current one, the answer belongs to an older request, so the screen is "loading".
 * That needs no reset step, and so no extra render, when the inputs change.
 */
export function useLoad<T>(fetcher: () => Promise<T>, inputs: readonly unknown[]): { load: Load<T>; reload: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState<{ token: string; load: Finished<T> } | null>(null)

  const token = `${attempt}:${JSON.stringify(inputs)}`

  useEffect(() => {
    // If the screen is left before the answer arrives, ignore the answer.
    let cancelled = false
    fetcher()
      .then((data) => {
        if (!cancelled) setResult({ token, load: { kind: 'ready', data } })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        const message = error instanceof Error ? error.message : 'Something went wrong.'
        const status = typeof error === 'object' && error !== null && 'status' in error && typeof error.status === 'number' ? error.status : 0
        setResult({ token, load: { kind: 'error', message, status } })
      })
    return () => {
      cancelled = true
    }
    // The token already captures every input the fetcher depends on.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token])

  const reload = useCallback(() => setAttempt((n) => n + 1), [])
  const load: Load<T> = result !== null && result.token === token ? result.load : { kind: 'loading' }
  return { load, reload }
}
