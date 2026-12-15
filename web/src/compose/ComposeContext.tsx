import { Toast, ToastTitle, Toaster, useId, useToastController } from '@fluentui/react-components'
import { createContext, type ReactNode, useCallback, useContext, useState } from 'react'
import { useMe } from '../api/queries'
import { ComposeDrawer } from './ComposeDrawer'
import type { Draft } from './draft'

type OpenCompose = (draft: Draft) => void

const ComposeContext = createContext<OpenCompose | undefined>(undefined)

/** Holds the one message being written; anything below may open it with a draft. */
export function ComposeProvider({ children }: { readonly children: ReactNode }) {
  const me = useMe()
  const [open, setOpen] = useState<{ draft: Draft; key: number } | undefined>()
  const toasterId = useId('compose-toaster')
  const { dispatchToast } = useToastController(toasterId)
  // A new key starts a fresh form, even for the same draft twice.
  const openCompose = useCallback((draft: Draft) => setOpen((o) => ({ draft, key: (o?.key ?? 0) + 1 })), [])

  return (
    <ComposeContext.Provider value={openCompose}>
      {children}
      <Toaster toasterId={toasterId} position="bottom-end" />
      {open && me.data && (
        <ComposeDrawer
          key={open.key}
          initial={open.draft}
          from={me.data.email}
          onClose={() => setOpen(undefined)}
          onSent={() => {
            setOpen(undefined)
            dispatchToast(
              <Toast>
                <ToastTitle>Message sent</ToastTitle>
              </Toast>,
              { intent: 'success' },
            )
          }}
        />
      )}
    </ComposeContext.Provider>
  )
}

// eslint-disable-next-line react/only-export-components -- the hook belongs with its provider
export function useCompose(): OpenCompose {
  const open = useContext(ComposeContext)
  if (!open) {
    throw new Error('useCompose needs a ComposeProvider')
  }
  return open
}
