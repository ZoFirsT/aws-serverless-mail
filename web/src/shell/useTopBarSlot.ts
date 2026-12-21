import { createContext, useContext } from 'react'

export interface TopBarSlot {
  /** The element in the top bar a page may fill, once the bar is on screen. */
  readonly element: HTMLElement | null
  readonly setElement: (element: HTMLElement | null) => void
}

export const TopBarSlotContext = createContext<TopBarSlot | undefined>(undefined)

/** For the bar: the ref of the element it offers. */
export function useTopBarSlotRef(): ((element: HTMLElement | null) => void) | undefined {
  return useContext(TopBarSlotContext)?.setElement
}

/** For a page: where to put its part of the bar, or null where there is no bar (a page on its own, in a test). */
export function useTopBarSlot(): HTMLElement | null {
  return useContext(TopBarSlotContext)?.element ?? null
}
