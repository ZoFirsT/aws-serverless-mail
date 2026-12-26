import { Caption1, Field, MessageBar, MessageBarBody, Textarea, makeStyles, tokens } from '@fluentui/react-components'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { SIGNATURE_KEY, useSignature } from '../api/queries'
import type { Signature } from '../api/types'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'
import { SettingsCard } from './SettingsCard'
import { useDraft } from './useDraft'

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
  count: { color: tokens.colorNeutralForeground3 },
  box: { minHeight: '140px' },
})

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

/** The signature added under each new message, reply and forward. */
export function SignatureCard() {
  const styles = useStyles()
  const { t } = useI18n()
  const signature = useSignature()
  const saved = signature.data?.text
  const draft = useDraft(saved ?? '')
  const save = useSaveSignature(draft.discard)
  const text = draft.value
  const ready = saved !== undefined
  const left = MAX_SIGNATURE_CHARS - [...text].length
  const problem = left < 0 ? t.signature.tooLong : signatureProblem(text, t)
  const failure = signature.error ?? save.error

  return (
    <SettingsCard
      title={t.signature.title}
      form={{
        dirty: draft.dirty,
        saving: save.isPending,
        saved: save.isSuccess,
        valid: ready && problem === undefined,
        onSave: () => save.mutate(text),
        onDiscard: () => {
          draft.discard()
          save.reset()
        },
      }}
    >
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
          onChange={(_, data) => draft.edit(data.value)}
        />
      </Field>
      <Caption1 className={styles.count} aria-live="polite">
        {t.signature.left(left)}
      </Caption1>
      {failure && (
        <MessageBar intent="error" politeness="assertive">
          <MessageBarBody>{errorMessage(failure, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </SettingsCard>
  )
}
