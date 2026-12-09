import type { MouseEvent } from 'react'

/**
 * Takes the reader to the element with this id, moves keyboard focus onto it (so a screen reader announces
 * where they landed) and scrolls there smoothly unless they asked for less motion. When the element is
 * not on the page the click is left alone, so the link still works as an ordinary address.
 */
export function jumpTo(id: string, event: MouseEvent) {
  const target = document.getElementById(id)
  if (target === null) return
  event.preventDefault()
  const calm = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  target.scrollIntoView({ behavior: calm ? 'auto' : 'smooth', block: 'start' })
  target.focus({ preventScroll: true })
}

/** The element id a finding card carries, so a link can point at it. */
export function findingAnchor(discrepancyId: string): string {
  return `finding-${discrepancyId}`
}
