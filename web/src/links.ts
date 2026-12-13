import type { MouseEvent } from 'react'

/**
 * Lets an in-app link open in a new tab or window as usual, but handles a
 * plain left click inside the app.
 */
export function handleInAppClick(event: MouseEvent, go: () => void): void {
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
    return
  }
  event.preventDefault()
  go()
}
