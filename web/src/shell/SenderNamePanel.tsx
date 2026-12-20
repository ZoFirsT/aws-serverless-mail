import {
  Button,
  DrawerBody,
  DrawerFooter,
  DrawerHeader,
  DrawerHeaderTitle,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
  OverlayDrawer,
  Text,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Dismiss24Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useId, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { IDENTITIES_KEY, useIdentities } from '../api/queries'
import type { Identity } from '../api/types'
import { nameProblem, senderLabel } from '../compose/draft'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

const useStyles = makeStyles({
  form: { display: 'grid', gap: tokens.spacingVerticalM, alignContent: 'start' },
  preview: { overflowWrap: 'anywhere' },
  footer: { justifyContent: 'flex-start' },
})

interface SenderNamePanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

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

/** A side panel for the name recipients see with my address. */
export function SenderNamePanel({ open, onClose }: SenderNamePanelProps) {
  const identities = useIdentities()
  const { t } = useI18n()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.senderName.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      {/* A fresh form each time the panel opens, starting from the saved name. */}
      <SenderNameForm
        key={String(open)}
        mailbox={identities.data?.[0]}
        loadError={identities.isError ? errorMessage(identities.error, t.errors) : undefined}
        onClose={onClose}
      />
    </OverlayDrawer>
  )
}

interface SenderNameFormProps {
  /** My own address with the saved name; undefined until loaded. */
  readonly mailbox: Identity | undefined
  readonly loadError: string | undefined
  readonly onClose: () => void
}

function SenderNameForm({ mailbox, loadError, onClose }: SenderNameFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const formId = useId()
  // What the user typed; until then, the saved name.
  const [edited, setEdited] = useState<string>()
  const typed = edited ?? mailbox?.name ?? ''
  // As the API saves it.
  const name = typed.trim().replace(/\s+/g, ' ')
  const save = useSaveSenderName(onClose)
  const problem = nameProblem(name, t.compose)
  const ready = mailbox !== undefined && !save.isPending && problem === undefined
  const error = loadError ?? (save.isError ? errorMessage(save.error, t.errors) : undefined)

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (ready) {
      save.mutate(name)
    }
  }

  return (
    <>
      <DrawerBody>
        <form id={formId} className={styles.form} onSubmit={submit} noValidate>
          <Field
            label={t.senderName.label}
            hint={t.senderName.hint}
            validationState={problem ? 'error' : 'none'}
            validationMessage={problem}
          >
            <Input value={typed} disabled={!mailbox} readOnly={save.isPending} autoComplete="name" onChange={(_, data) => setEdited(data.value)} />
          </Field>
          {mailbox && !problem && (
            <div>
              <Text block weight="semibold">
                {t.senderName.preview}
              </Text>
              <Text className={styles.preview}>{senderLabel(mailbox.address, name)}</Text>
            </div>
          )}
          {error && (
            <MessageBar intent="error" politeness="assertive">
              <MessageBarBody>{error}</MessageBarBody>
            </MessageBar>
          )}
        </form>
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button appearance="primary" type="submit" form={formId} disabled={!ready}>
          {save.isPending ? t.common.saving : t.common.save}
        </Button>
        <Button onClick={onClose}>{t.common.cancel}</Button>
      </DrawerFooter>
    </>
  )
}
