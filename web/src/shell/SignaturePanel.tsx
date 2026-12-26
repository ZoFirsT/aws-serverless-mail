import {
  Button,
  Caption1,
  DrawerBody,
  DrawerFooter,
  DrawerHeader,
  DrawerHeaderTitle,
  Field,
  MessageBar,
  MessageBarBody,
  OverlayDrawer,
  Textarea,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Dismiss24Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { SIGNATURE_KEY, useSignature } from '../api/queries'
import type { Signature } from '../api/types'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

/** The API's limits (backend/internal/api/settings.go), checked here first. */
const MAX_SIGNATURE_CHARS = 1000
const MAX_SIGNATURE_LINES = 20

/** What the API would refuse, said before asking it; it trims trailing blank lines as here. */
function signatureProblem(text: string, t: Messages): string | undefined {
  const lines = text.replace(/\s+$/, '').split('\n')
  if (lines.length > MAX_SIGNATURE_LINES) {
    return t.signature.tooManyLines(MAX_SIGNATURE_LINES)
  }
  if (lines.some((line) => line.startsWith('>'))) {
    return t.signature.quoteLine
  }
  return undefined
}

const useStyles = makeStyles({
  body: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM, alignContent: 'start' },
  count: { color: tokens.colorNeutralForeground3 },
  box: { minHeight: '160px' },
  footer: { justifyContent: 'flex-start' },
})

interface SignaturePanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

function useSaveSignature(onSaved: () => void) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (text: string) => (await api.send<Signature>('PUT', '/api/settings/signature', { text })).data,
    onSuccess: (saved) => {
      client.setQueryData(SIGNATURE_KEY, saved)
      onSaved()
    },
  })
}

/** A side panel for the signature added under each new message, reply and forward. */
export function SignaturePanel({ open, onClose }: SignaturePanelProps) {
  const signature = useSignature()
  const { t } = useI18n()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.signature.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      {/* A fresh form each time the panel opens, starting from the saved text. */}
      <SignatureForm
        key={String(open)}
        saved={signature.data?.text}
        loadError={signature.isError ? errorMessage(signature.error, t.errors) : undefined}
        onClose={onClose}
      />
    </OverlayDrawer>
  )
}

interface SignatureFormProps {
  /** Undefined until the saved signature has loaded. */
  readonly saved: string | undefined
  readonly loadError: string | undefined
  readonly onClose: () => void
}

function SignatureForm({ saved, loadError, onClose }: SignatureFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  // What the user typed; until then, the saved signature.
  const [edited, setEdited] = useState<string>()
  const text = edited ?? saved ?? ''
  const save = useSaveSignature(onClose)
  const ready = saved !== undefined
  const left = MAX_SIGNATURE_CHARS - [...text].length
  const problem = left < 0 ? t.signature.tooLong : signatureProblem(text, t)
  const error = loadError ?? (save.isError ? errorMessage(save.error, t.errors) : undefined)

  return (
    <>
      <DrawerBody className={styles.body}>
        <Field
          label={t.signature.title}
          hint={t.signature.hint}
          validationState={problem ? 'error' : 'none'}
          validationMessage={problem}
        >
          <Textarea
            className={styles.box}
            value={text}
            disabled={!ready || save.isPending}
            resize="vertical"
            onChange={(_, data) => setEdited(data.value)}
          />
        </Field>
        <Caption1 className={styles.count} aria-live="polite">
          {t.signature.left(left)}
        </Caption1>
        {error && (
          <MessageBar intent="error" politeness="assertive">
            <MessageBarBody>{error}</MessageBarBody>
          </MessageBar>
        )}
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button appearance="primary" disabled={!ready || save.isPending || problem !== undefined} onClick={() => save.mutate(text)}>
          {save.isPending ? t.common.saving : t.common.save}
        </Button>
        <Button onClick={onClose}>{t.common.cancel}</Button>
      </DrawerFooter>
    </>
  )
}
