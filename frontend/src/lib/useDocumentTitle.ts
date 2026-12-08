import { useEffect } from 'react'
import { APP_NAME } from './brand'

/** Puts the screen's name in the browser tab, so several tabs can be told apart and history reads clearly. */
export function useDocumentTitle(title: string): void {
  useEffect(() => {
    document.title = title === '' ? APP_NAME : `${title} · ${APP_NAME}`
  }, [title])
}
