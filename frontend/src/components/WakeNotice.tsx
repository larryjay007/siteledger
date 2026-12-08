import { useSyncExternalStore } from 'react'
import { isWaking, subscribeWaking } from '../api/wake'

/** Tells people why the app is slow when the free host is waking its server up, instead of showing an error. */
export function WakeNotice() {
  const waking = useSyncExternalStore(subscribeWaking, isWaking)
  if (!waking) return null
  return (
    <div className="wake-notice" role="status">
      <div className="container">
        The server was idle and is waking up. This can take up to a minute; the page will carry on by itself.
      </div>
    </div>
  )
}
