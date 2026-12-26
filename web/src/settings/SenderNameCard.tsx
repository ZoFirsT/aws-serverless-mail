import { Field, Input, MessageBar, MessageBarBody, Text, makeStyles } from '@fluentui/react-components'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { IDENTITIES_KEY, useIdentities } from '../api/queries'
import type { Identity } from '../api/types'
import { nameProblem, senderLabel } from '../compose/draft'
import { useI18n } from '../i18n/useI18n'
import { SettingsCard } from './SettingsCard'
import { useDraft } from './useDraft'

const useStyles = makeStyles({
  preview: { overflowWrap: 'anywhere' },
})

function useSaveSenderName(onSaved: () => void) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (name: string) => (await api.send<{ name: string }>('PUT', '/api/settings/sender-name', { name })).data,
    onSuccess: async ({ name }) => {
      // A list asked for before the save would put the old name back.
      await client.cancelQueries({ queryKey: IDENTITIES_KEY })
      // Compose reads the name with my addresses; the next message has the new one.
      client.setQueryData<Identity[]>(IDENTITIES_KEY, (list) => list?.map((identity) => ({ ...identity, name })))
      onSaved()
    },
  })
}

/** The name recipients see with my address. */
export function SenderNameCard() {
  const styles = useStyles()
  const { t } = useI18n()
  const identities = useIdentities()
  // My own address with the saved name; undefined until loaded.
  const mailbox = identities.data?.[0]
  const draft = useDraft(mailbox?.name ?? '')
  // As the API saves it.
  const name = draft.value.trim().replace(/\s+/g, ' ')
  const save = useSaveSenderName(draft.discard)
  const problem = nameProblem(name, t.compose)
  const failure = identities.error ?? save.error

  return (
    <SettingsCard
      title={t.senderName.title}
      form={{
        dirty: draft.dirty,
        saving: save.isPending,
        saved: save.isSuccess,
        valid: mailbox !== undefined && problem === undefined,
        onSave: () => save.mutate(name),
        onDiscard: () => {
          draft.discard()
          save.reset()
        },
      }}
    >
      <Field
        label={t.senderName.label}
        hint={t.senderName.hint}
        validationState={problem ? 'error' : 'none'}
        validationMessage={problem}
      >
        <Input value={draft.value} disabled={!mailbox} readOnly={save.isPending} autoComplete="name" onChange={(_, data) => draft.edit(data.value)} />
      </Field>
      {mailbox && !problem && (
        <div>
          <Text block weight="semibold">
            {t.senderName.preview}
          </Text>
          <Text className={styles.preview}>{senderLabel(mailbox.address, name)}</Text>
        </div>
      )}
      {failure && (
        <MessageBar intent="error" politeness="assertive">
          <MessageBarBody>{errorMessage(failure, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </SettingsCard>
  )
}
