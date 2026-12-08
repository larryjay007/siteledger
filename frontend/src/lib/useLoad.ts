import { useCallback, useEffect, useRef, useState } from 'react'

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
 * `reload` runs it again, for a "Try again" button: the screen goes back to "loading".
 * `refresh` runs it again quietly: the screen keeps showing what it has, and a failed refresh
 * is ignored, so a list can follow a background job without flickering.
 *
 * With `keepPrevious`, a change of inputs after the first answer also keeps showing the last
 * answer until the new one arrives, as long as the FIRST input is unchanged (it names the
 * project or document, so another project's numbers are never shown by mistake).
 *
 * How it avoids showing stale data: every result is stored together with a "token" that
 * names the request it answers (the inputs plus the attempt number). If the stored token is
 * not the current one, the answer belongs to an older request, so the screen is "loading".
 * That needs no reset step, and so no extra render, when the inputs change.
 */
export function useLoad<T>(
  fetcher: () => Promise<T>,
  inputs: readonly unknown[],
  options: { keepPrevious?: boolean } = {},
): { load: Load<T>; reload: () => void; refresh: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [refreshes, setRefreshes] = useState(0)
  const [result, setResult] = useState<{ token: string; scope: string; load: Finished<T> } | null>(null)
  // The token of the last answer that arrived, so a failed quiet refresh can be told from a first failure.
  const answeredToken = useRef('')

  const scope = JSON.stringify(inputs[0])
  const token = `${attempt}:${JSON.stringify(inputs)}`

  useEffect(() => {
    // If the screen is left before the answer arrives, ignore the answer.
    let cancelled = false
    const quiet = answeredToken.current === token
    fetcher()
      .then((data) => {
        if (cancelled) return
        answeredToken.current = token
        setResult({ token, scope, load: { kind: 'ready', data } })
      })
      .catch((error: unknown) => {
        if (cancelled || quiet) return
        const message = error instanceof Error ? error.message : 'Something went wrong.'
        const status = typeof error === 'object' && error !== null && 'status' in error && typeof error.status === 'number' ? error.status : 0
        setResult({ token, scope, load: { kind: 'error', message, status } })
      })
    return () => {
      cancelled = true
    }
    // The token already captures every input the fetcher depends on; `refreshes` only asks for another run.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token, refreshes])

  const reload = useCallback(() => setAttempt((n) => n + 1), [])
  const refresh = useCallback(() => setRefreshes((n) => n + 1), [])
  const current = result !== null && result.token === token
  const keep = options.keepPrevious === true && result !== null && result.scope === scope && result.load.kind === 'ready'
  const load: Load<T> = result !== null && (current || keep) ? result.load : { kind: 'loading' }
  return { load, reload, refresh }
}
