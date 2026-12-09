import { createContext, useContext } from 'react'

/**
 * True while a read-only project (the shared demo) is on screen. Every control that changes
 * something asks this and shows words instead, so a visitor is told why and what to do, not
 * handed a button that fails.
 */
export const ReadOnlyContext = createContext(false)

export function useReadOnly(): boolean {
  return useContext(ReadOnlyContext)
}
