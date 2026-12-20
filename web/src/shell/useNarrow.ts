import { useSyncExternalStore } from 'react'

/** Up to this width the mailbox shows one pane at a time: the list or a message. */
const NARROW = '(max-width: 900px)'
/** The same limit, as a key for makeStyles. */
export const NARROW_MEDIA = `@media ${NARROW}`

function narrowQuery(): MediaQueryList | undefined {
  return typeof window.matchMedia === 'function' ? window.matchMedia(NARROW) : undefined
}

function subscribe(onChange: () => void): () => void {
  const query = narrowQuery()
  query?.addEventListener('change', onChange)
  return () => query?.removeEventListener('change', onChange)
}

/** Whether the window is too narrow for the folders to stay beside the mail (#114). */
export function useNarrow(): boolean {
  return useSyncExternalStore(subscribe, () => narrowQuery()?.matches ?? false)
}
