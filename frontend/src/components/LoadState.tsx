import type { ReactNode } from 'react'

interface StateBoxProps {
  children: ReactNode
}

/** Shown while data is on its way. */
export function Loading({ children }: StateBoxProps) {
  return (
    <p className="state state--loading" role="status">
      {children}
    </p>
  )
}

interface ErrorBoxProps {
  message: string
  /** When given, a "Try again" button is shown. */
  onRetry?: () => void
}

/** Shown when something failed. Always says what happened in plain words. */
export function ErrorBox({ message, onRetry }: ErrorBoxProps) {
  return (
    <div className="state state--error" role="alert">
      <p>{message}</p>
      {onRetry && (
        <button type="button" className="button button--secondary" onClick={onRetry}>
          Try again
        </button>
      )}
    </div>
  )
}

/** Shown when there is nothing yet, and says what to do about it. */
export function EmptyState({ children }: StateBoxProps) {
  return <div className="state state--empty">{children}</div>
}
