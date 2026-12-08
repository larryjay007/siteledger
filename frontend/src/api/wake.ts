// A free host puts an idle server to sleep and takes up to a minute to wake it on the next visit.
// While the app is waiting for that, this small store lets the page say so, instead of showing an error.

// A count, not a flag: several requests can be waiting at once, and the notice stays until the last is done.
let waiting = 0
const listeners = new Set<() => void>()

function changed(): void {
  listeners.forEach((listener) => listener())
}

/** A request found the server asleep and started waiting for it. Pair every call with endWaiting. */
export function beginWaiting(): void {
  waiting++
  changed()
}

export function endWaiting(): void {
  waiting = Math.max(0, waiting - 1)
  changed()
}

export function subscribeWaking(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function isWaking(): boolean {
  return waiting > 0
}
