import { Toast, ToastTitle, Toaster, useId, useToastController } from '@fluentui/react-components'
import { createContext, lazy, type ReactNode, Suspense, useCallback, useContext, useState } from 'react'
import { useMe, useSignature } from '../api/queries'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { type Draft, withSignature } from './draft'
import { useI18n } from '../i18n/useI18n'

type OpenCompose = (draft: Draft) => void

interface DrawerProps {
  readonly initial: Draft
  readonly from: string
  readonly onClose: (savedDraft?: boolean) => void
  readonly onSent: () => void
}

/** Shown in place of the drawer when its code could not be fetched (offline, or a release replaced it). */
function EditorUnavailable({ onClose }: DrawerProps) {
  const { t } = useI18n()
  return (
    <ConfirmDialog
      open
      title={t.compose.editorFailedTitle}
      confirmLabel={t.compose.reload}
      onCancel={onClose}
      onConfirm={() => window.location.reload()}
    >
      {t.compose.editorFailedBody}
    </ConfirmDialog>
  )
}

// The editor is the largest library in the app; it loads with the first message written.
const ComposeDrawer = lazy(() =>
  import('./ComposeDrawer').then(
    (m) => ({ default: m.ComposeDrawer }),
    () => ({ default: EditorUnavailable }),
  ),
)

const ComposeContext = createContext<OpenCompose | undefined>(undefined)

/** Holds the one message being written; anything below may open it with a draft. */
export function ComposeProvider({ children }: { readonly children: ReactNode }) {
  const me = useMe()
  const { t } = useI18n()
  const [open, setOpen] = useState<{ draft: Draft; key: number } | undefined>()
  const toasterId = useId('compose-toaster')
  const { dispatchToast } = useToastController(toasterId)
  const notify = useCallback(
    (title: string) =>
      dispatchToast(
        <Toast>
          <ToastTitle>{title}</ToastTitle>
        </Toast>,
        { intent: 'success' },
      ),
    [dispatchToast],
  )
  // A new key starts a fresh form, even for the same draft twice.
  // Loaded with the page, so the first message already has it.
  const signature = useSignature().data?.text
  const openCompose = useCallback(
    (draft: Draft) => setOpen((o) => ({ draft: withSignature(draft, signature), key: (o?.key ?? 0) + 1 })),
    [signature],
  )

  return (
    <ComposeContext.Provider value={openCompose}>
      {children}
      <Toaster toasterId={toasterId} position="bottom-end" />
      {open && me.data && (
        <Suspense fallback={null}>
          <ComposeDrawer
            key={open.key}
            initial={open.draft}
            from={me.data.email}
            onClose={(savedDraft) => {
              setOpen(undefined)
              if (savedDraft) {
                notify(t.compose.draftSaved)
              }
            }}
            onSent={() => {
              setOpen(undefined)
              notify(t.compose.messageSent)
            }}
          />
        </Suspense>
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
