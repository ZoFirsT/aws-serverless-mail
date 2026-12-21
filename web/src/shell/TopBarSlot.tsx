import { type ReactNode, useMemo, useState } from 'react'
import { TopBarSlotContext } from './useTopBarSlot'

/**
 * The middle of the top bar belongs to the page under it: the mailbox puts its
 * search there, where every Amazon site has its search. The bar and the page
 * are siblings, so they meet through this.
 */
export function TopBarSlotProvider({ children }: { readonly children: ReactNode }) {
  const [element, setElement] = useState<HTMLElement | null>(null)
  const slot = useMemo(() => ({ element, setElement }), [element])
  return <TopBarSlotContext.Provider value={slot}>{children}</TopBarSlotContext.Provider>
}
