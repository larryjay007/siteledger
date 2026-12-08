import { useEffect, useRef, useState } from 'react'
import { useReducedMotion } from './useReducedMotion'

/** Counts from the last shown number to `target` in a short ease-out. With reduced motion it jumps straight there. */
export function useCountUp(target: number, duration = 700): number {
  const reduced = useReducedMotion()
  const [shown, setShown] = useState(reduced ? target : 0)
  const from = useRef(reduced ? target : 0)

  useEffect(() => {
    if (reduced) {
      from.current = target
      return
    }
    const start = performance.now()
    const begin = from.current
    let frame = 0
    const step = (now: number) => {
      const t = Math.min(1, (now - start) / duration)
      const eased = 1 - Math.pow(1 - t, 3)
      const value = Math.round(begin + (target - begin) * eased)
      from.current = value
      setShown(value)
      if (t < 1) frame = requestAnimationFrame(step)
    }
    frame = requestAnimationFrame(step)
    return () => cancelAnimationFrame(frame)
  }, [target, duration, reduced])

  // With reduced motion the target is shown at once, with no stepping.
  return reduced ? target : shown
}
