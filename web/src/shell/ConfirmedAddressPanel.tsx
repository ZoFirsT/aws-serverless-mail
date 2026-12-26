import {
  Body1,
  Button,
  Caption1,
  DrawerBody,
  DrawerHeader,
  DrawerHeaderTitle,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
  OverlayDrawer,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Dismiss24Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import type { ConfirmedAddress } from '../api/types'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { CODE_INPUT_LENGTH, readCode } from '../ui/oneTimeCode'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'
import { DANGER_TONE } from '../design/componentStyles'

/** A plain address: what the API takes (plainAddress in backend/internal/api/recovery.go). */
const PLAIN_ADDRESS = /^[^\s@,<>()[\]]+@[^\s@,<>()[\]]+\.[^\s@,<>()[\]]+$/

const useStyles = makeStyles({
  body: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM, alignContent: 'start' },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', flexWrap: 'wrap', gap: tokens.spacingHorizontalS },
  form: { display: 'grid', gap: tokens.spacingVerticalM },
})

const NONE: ConfirmedAddress = { verified: false, pending: false }

/** What the panel says about its setting: forwarding and password recovery have the same words for the same steps. */
export type ConfirmedAddressWords = Messages['recovery']

/** The panel's three requests; each answer becomes the address shown. */
function useAddressActions(path: string, queryKey: QueryKey) {
  const api = useApi()
  const client = useQueryClient()
  const show = (address: ConfirmedAddress) => client.setQueryData(queryKey, address)
  const start = useMutation({
    mutationFn: async (address: string) => (await api.send<ConfirmedAddress>('PUT', path, { address })).data,
    onSuccess: show,
  })
  const verify = useMutation({
    mutationFn: async (code: string) => (await api.send<ConfirmedAddress>('POST', `${path}/verify`, { code })).data,
    onSuccess: show,
  })
  const remove = useMutation({
    mutationFn: async () => {
      await api.send<unknown>('DELETE', path)
    },
    onSuccess: () => show(NONE),
  })
  return { start, verify, remove }
}

interface ConfirmedAddressPanelProps {
  readonly open: boolean
  readonly onClose: () => void
  readonly words: ConfirmedAddressWords
  /** The setting's API path; its code goes to `{path}/verify`. */
  readonly path: string
  readonly queryKey: QueryKey
  /** The query that reads the setting. */
  readonly setting: { readonly data?: ConfirmedAddress; readonly isError: boolean; readonly error: Error | null }
  /** Shown while no address is in use: why there is none. */
  readonly notice?: string
}

/** A side panel for one address outside the platform, which works once the code sent to it is entered here. */
export function ConfirmedAddressPanel({ open, onClose, words, path, queryKey, setting, notice }: ConfirmedAddressPanelProps) {
  const styles = useStyles()
  const { t } = useI18n()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {words.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Body1>{words.hint}</Body1>
        <Caption1 className={styles.muted}>{words.rules}</Caption1>
        {setting.isError && (
          <MessageBar intent="error" politeness="assertive">
            <MessageBarBody>{errorMessage(setting.error, t.errors)}</MessageBarBody>
          </MessageBar>
        )}
        {/* A fresh form each time the panel opens. */}
        {setting.data && <SettingForm key={String(open)} current={setting.data} words={words} path={path} queryKey={queryKey} notice={notice} />}
      </DrawerBody>
    </OverlayDrawer>
  )
}

type Actions = ReturnType<typeof useAddressActions>
type State = 'address' | 'code' | 'active'

interface SettingFormProps extends Pick<ConfirmedAddressPanelProps, 'words' | 'path' | 'queryKey' | 'notice'> {
  readonly current: ConfirmedAddress
}

function SettingForm({ current, words, path, queryKey, notice }: SettingFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [changing, setChanging] = useState(false)
  const actions = useAddressActions(path, queryKey)
  const state: State = changing || (!current.verified && !current.pending) ? 'address' : current.verified ? 'active' : 'code'
  const status = useRef<HTMLDivElement>(null)
  const first = useRef(true)
  // When the panel turns to another state, focus goes to what it now says,
  // so a screen reader reads it and focus does not fall out of the drawer.
  useEffect(() => {
    if (first.current) {
      first.current = false
      return
    }
    status.current?.focus()
  }, [state])

  // Only the last action's failure is shown.
  const run = <T,>(action: () => T): T => {
    actions.start.reset()
    actions.verify.reset()
    actions.remove.reset()
    return action()
  }
  const error = actions.start.error ?? actions.verify.error ?? actions.remove.error
  const address = current.address ?? ''
  const said: Record<State, string> = {
    address: notice ?? (changing && address ? words.changeStops(address) : ''),
    code: words.codeSent(address),
    active: words.active(address),
  }

  return (
    <>
      <div ref={status} tabIndex={-1} role="status">
        {said[state] && <Body1>{said[state]}</Body1>}
      </div>
      {state === 'address' && (
        <AddressForm
          initial={address}
          words={words}
          actions={actions}
          run={run}
          onSent={() => setChanging(false)}
          onBack={changing ? () => setChanging(false) : undefined}
        />
      )}
      {state === 'code' && <CodeForm address={address} words={words} actions={actions} run={run} onChange={() => setChanging(true)} />}
      {state === 'active' && (
        <div className={styles.actions}>
          <Button disabled={actions.remove.isPending} onClick={() => setChanging(true)}>
            {words.change}
          </Button>
          <Button data-tone={DANGER_TONE} disabled={actions.remove.isPending} onClick={() => run(() => actions.remove.mutate())}>
            {actions.remove.isPending ? words.removing : words.remove}
          </Button>
        </div>
      )}
      {error && (
        <MessageBar intent="error" politeness="assertive">
          <MessageBarBody>{errorMessage(error, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </>
  )
}

type Run = <T>(action: () => T) => T

/** A form, so Enter submits it. */
function Form({ onSubmit, children }: { readonly onSubmit: () => void; readonly children: ReactNode }) {
  const styles = useStyles()
  const submit = (event: FormEvent) => {
    event.preventDefault()
    onSubmit()
  }
  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      {children}
    </form>
  )
}

interface AddressFormProps {
  readonly initial: string
  readonly words: ConfirmedAddressWords
  readonly actions: Actions
  readonly run: Run
  readonly onSent: () => void
  /** Set when changing an address in use: back to it. */
  readonly onBack?: () => void
}

function AddressForm({ initial, words, actions, run, onSent, onBack }: AddressFormProps) {
  const styles = useStyles()
  const [address, setAddress] = useState(initial)
  const trimmed = address.trim().toLowerCase()
  const problem = trimmed !== '' && !PLAIN_ADDRESS.test(trimmed) ? words.notAnAddress : undefined
  const busy = actions.start.isPending || actions.remove.isPending
  const ready = !busy && trimmed !== '' && problem === undefined
  return (
    <Form onSubmit={() => ready && run(() => actions.start.mutate(trimmed, { onSuccess: onSent }))}>
      <Field label={words.address} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input
          type="email"
          name="confirmed-address"
          autoComplete="email"
          spellCheck={false}
          value={address}
          disabled={busy}
          onChange={(_, data) => setAddress(data.value)}
        />
      </Field>
      <div className={styles.actions}>
        <Button appearance="primary" type="submit" disabled={!ready}>
          {actions.start.isPending ? words.sending : words.sendCode}
        </Button>
        {onBack && (
          <Button disabled={busy} onClick={onBack}>
            {words.back}
          </Button>
        )}
      </div>
    </Form>
  )
}

interface CodeFormProps {
  readonly address: string
  readonly words: ConfirmedAddressWords
  readonly actions: Actions
  readonly run: Run
  readonly onChange: () => void
}

function CodeForm({ address, words, actions, run, onChange }: CodeFormProps) {
  const styles = useStyles()
  const [code, setCode] = useState('')
  const typed = readCode(code)
  const problem = code !== '' && typed === undefined ? words.codeShape : undefined
  const busy = actions.verify.isPending || actions.start.isPending || actions.remove.isPending
  // A wrong code or a new one leaves nothing to fix in the box: it empties.
  const clear = { onError: () => setCode(''), onSuccess: () => setCode('') }
  return (
    <Form onSubmit={() => !busy && typed && run(() => actions.verify.mutate(typed, { onError: () => setCode('') }))}>
      <Field label={words.code} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input
          name="confirmation-code"
          autoComplete="one-time-code"
          autoCapitalize="characters"
          spellCheck={false}
          maxLength={CODE_INPUT_LENGTH}
          value={code}
          disabled={busy}
          onChange={(_, data) => setCode(data.value)}
        />
      </Field>
      <div className={styles.actions}>
        <Button appearance="primary" type="submit" disabled={busy || typed === undefined}>
          {actions.verify.isPending ? words.verifying : words.verify}
        </Button>
        <Button disabled={busy} onClick={() => run(() => actions.start.mutate(address, clear))}>
          {words.newCode}
        </Button>
        <Button disabled={busy} onClick={onChange}>
          {words.change}
        </Button>
        <Button disabled={busy} onClick={() => run(() => actions.remove.mutate())}>
          {words.cancel}
        </Button>
      </div>
    </Form>
  )
}
