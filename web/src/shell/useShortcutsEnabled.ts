import { useSyncExternalStore } from 'react'

/** Kept in this browser, as the colour scheme is. */
export const SHORTCUTS_KEY = 'aws-serverless-mail.shortcuts'
const CHANGED = 'aws-serverless-mail:shortcuts'

function read(): boolean {
  try {
    return localStorage.getItem(SHORTCUTS_KEY) !== 'off'
  } catch {
    return true
  }
}

function subscribe(onChange: () => void): () => void {
  window.addEventListener(CHANGED, onChange)
  window.addEventListener('storage', onChange)
  return () => {
    window.removeEventListener(CHANGED, onChange)
    window.removeEventListener('storage', onChange)
  }
}

/**
 * Single-key shortcuts can be turned off (WCAG 2.1.4): screen-reader and
 * voice users would set them off by accident. On unless turned off.
 */
export function useShortcutsEnabled(): boolean {
  return useSyncExternalStore(subscribe, read, () => true)
}

export function setShortcutsEnabled(on: boolean): void {
  try {
    localStorage.setItem(SHORTCUTS_KEY, on ? 'on' : 'off')
  } catch {
    // Storage blocked: the switch cannot be kept.
  }
  window.dispatchEvent(new Event(CHANGED))
}
