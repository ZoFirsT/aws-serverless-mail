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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { ApiError, errorMessage } from '../api/client'
import { FORWARDING_KEY, useForwarding } from '../api/queries'
import type { Forwarding } from '../api/types'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

/** A plain address: what the API takes (backend/internal/api/forwarding.go). */
const PLAIN_ADDRESS = /^[^\s@,<>()[\]]+@[^\s@,<>()[\]]+\.[^\s@,<>()[\]]+$/
const CODE = /^\d{8}$/

const useStyles = makeStyles({
  body: { display: 'grid', gap: tokens.spacingVerticalM, alignContent: 'start' },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', flexWrap: 'wrap', gap: tokens.spacingHorizontalS },
  form: { display: 'grid', gap: tokens.spacingVerticalM },
})

const OFF: Forwarding = { verified: false, pending: false }

/** The panel's three requests; each answer becomes the forwarding shown. */
function useForwardingActions() {
  const api = useApi()
  const client = useQueryClient()
  const show = (f: Forwarding) => client.setQueryData(FORWARDING_KEY, f)
  const start = useMutation({
    mutationFn: async (address: string) => (await api.send<Forwarding>('PUT', '/api/settings/forwarding', { address })).data,
    onSuccess: show,
  })
  const verify = useMutation({
    mutationFn: async (code: string) => (await api.send<Forwarding>('POST', '/api/settings/forwarding/verify', { code })).data,
    onSuccess: show,
  })
  const stop = useMutation({
    mutationFn: async () => {
      await api.send<unknown>('DELETE', '/api/settings/forwarding')
    },
    onSuccess: () => show(OFF),
  })
  return { start, verify, stop }
}

interface ForwardingPanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel to forward new Inbox mail to one verified outside address (#23). */
export function ForwardingPanel({ open, onClose }: ForwardingPanelProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const forwarding = useForwarding()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.forwarding.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Body1>{t.forwarding.hint}</Body1>
        <Caption1 className={styles.muted}>{t.forwarding.rules}</Caption1>
        {forwarding.isError && (
          <MessageBar intent="error" politeness="assertive">
            <MessageBarBody>{errorMessage(forwarding.error)}</MessageBarBody>
          </MessageBar>
        )}
        {/* A fresh form each time the panel opens. */}
        {forwarding.data && <ForwardingForm key={String(open)} current={forwarding.data} />}
      </DrawerBody>
    </OverlayDrawer>
  )
}

type Actions = ReturnType<typeof useForwardingActions>
type State = 'address' | 'code' | 'running'

/** Says what the API refused in the user's language, where the API's code is known. */
function failureText(error: Error, t: Messages): string {
  if (error instanceof ApiError && error.code === 'wrong_code') {
    return t.forwarding.wrongCode
  }
  if (error instanceof ApiError && error.code === 'too_many') {
    return t.forwarding.tooMany
  }
  return errorMessage(error)
}

function ForwardingForm({ current }: { readonly current: Forwarding }) {
  const styles = useStyles()
  const { t } = useI18n()
  const [changing, setChanging] = useState(false)
  const actions = useForwardingActions()
  const state: State = changing || (!current.verified && !current.pending) ? 'address' : current.verified ? 'running' : 'code'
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
    actions.stop.reset()
    return action()
  }
  const error = actions.start.error ?? actions.verify.error ?? actions.stop.error
  const address = current.address ?? ''
  const said: Record<State, string> = {
    address: changing && address ? t.forwarding.changeStops(address) : '',
    code: t.forwarding.codeSent(address),
    running: t.forwarding.forwardingTo(address),
  }

  return (
    <>
      <div ref={status} tabIndex={-1} role="status">
        {said[state] && <Body1>{said[state]}</Body1>}
      </div>
      {state === 'address' && (
        <AddressForm
          initial={address}
          actions={actions}
          run={run}
          onSent={() => setChanging(false)}
          onBack={changing ? () => setChanging(false) : undefined}
        />
      )}
      {state === 'code' && <CodeForm address={address} actions={actions} run={run} onChange={() => setChanging(true)} />}
      {state === 'running' && (
        <div className={styles.actions}>
          <Button disabled={actions.stop.isPending} onClick={() => setChanging(true)}>
            {t.forwarding.change}
          </Button>
          <Button appearance="primary" disabled={actions.stop.isPending} onClick={() => run(() => actions.stop.mutate())}>
            {actions.stop.isPending ? t.forwarding.stopping : t.forwarding.stop}
          </Button>
        </div>
      )}
      {error && (
        <MessageBar intent="error" politeness="assertive">
          <MessageBarBody>{failureText(error, t)}</MessageBarBody>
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
  readonly actions: Actions
  readonly run: Run
  readonly onSent: () => void
  /** Set when changing an address in use: back to it. */
  readonly onBack?: () => void
}

function AddressForm({ initial, actions, run, onSent, onBack }: AddressFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [address, setAddress] = useState(initial)
  const trimmed = address.trim().toLowerCase()
  const problem = trimmed !== '' && !PLAIN_ADDRESS.test(trimmed) ? t.forwarding.notAnAddress : undefined
  const busy = actions.start.isPending || actions.stop.isPending
  const ready = !busy && trimmed !== '' && problem === undefined
  return (
    <Form onSubmit={() => ready && run(() => actions.start.mutate(trimmed, { onSuccess: onSent }))}>
      <Field label={t.forwarding.address} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input
          type="email"
          name="forward-to"
          autoComplete="email"
          spellCheck={false}
          value={address}
          disabled={busy}
          onChange={(_, data) => setAddress(data.value)}
        />
      </Field>
      <div className={styles.actions}>
        <Button appearance="primary" type="submit" disabled={!ready}>
          {actions.start.isPending ? t.forwarding.sending : t.forwarding.sendCode}
        </Button>
        {onBack && (
          <Button disabled={busy} onClick={onBack}>
            {t.forwarding.back}
          </Button>
        )}
      </div>
    </Form>
  )
}

interface CodeFormProps {
  readonly address: string
  readonly actions: Actions
  readonly run: Run
  readonly onChange: () => void
}

function CodeForm({ address, actions, run, onChange }: CodeFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [code, setCode] = useState('')
  const problem = code !== '' && !CODE.test(code) ? t.forwarding.codeShape : undefined
  const busy = actions.verify.isPending || actions.start.isPending || actions.stop.isPending
  const ready = !busy && CODE.test(code)
  // A wrong code or a new one leaves nothing to fix in the box: it empties.
  const clear = { onError: () => setCode(''), onSuccess: () => setCode('') }
  return (
    <Form onSubmit={() => ready && run(() => actions.verify.mutate(code, { onError: () => setCode('') }))}>
      <Field label={t.forwarding.code} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input
          name="forwarding-code"
          inputMode="numeric"
          autoComplete="one-time-code"
          maxLength={20}
          value={code}
          disabled={busy}
          onChange={(_, data) => setCode(data.value.replace(/\D/g, '').slice(0, 8))}
        />
      </Field>
      <div className={styles.actions}>
        <Button appearance="primary" type="submit" disabled={!ready}>
          {actions.verify.isPending ? t.forwarding.verifying : t.forwarding.verify}
        </Button>
        <Button disabled={busy} onClick={() => run(() => actions.start.mutate(address, clear))}>
          {t.forwarding.newCode}
        </Button>
        <Button disabled={busy} onClick={onChange}>
          {t.forwarding.change}
        </Button>
        <Button disabled={busy} onClick={() => run(() => actions.stop.mutate())}>
          {t.forwarding.cancel}
        </Button>
      </div>
    </Form>
  )
}
