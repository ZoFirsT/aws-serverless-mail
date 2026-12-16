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
import { useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { FORWARDING_KEY, useForwarding } from '../api/queries'
import type { Forwarding } from '../api/types'
import { useI18n } from '../i18n/useI18n'

/** A plain address: what the API takes (backend/internal/api/forwarding.go). */
const PLAIN_ADDRESS = /^[^\s@,<>()[\]]+@[^\s@,<>()[\]]+\.[^\s@,<>()[\]]+$/
const CODE = /^\d{8}$/

const useStyles = makeStyles({
  body: { display: 'grid', gap: tokens.spacingVerticalM, alignContent: 'start' },
  muted: { color: tokens.colorNeutralForeground3 },
  actions: { display: 'flex', flexWrap: 'wrap', gap: tokens.spacingHorizontalS },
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
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.forwarding.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Body1>{t.forwarding.hint}</Body1>
        <Caption1 className={styles.muted}>{t.forwarding.rules}</Caption1>
        {forwarding.isError && (
          <MessageBar intent="error">
            <MessageBarBody>{errorMessage(forwarding.error)}</MessageBarBody>
          </MessageBar>
        )}
        {/* A fresh form each time the panel opens. */}
        {forwarding.data && <ForwardingForm key={String(open)} current={forwarding.data} />}
      </DrawerBody>
    </OverlayDrawer>
  )
}

function ForwardingForm({ current }: { readonly current: Forwarding }) {
  const [changing, setChanging] = useState(false)
  const actions = useForwardingActions()
  if (current.verified && !changing) {
    return <Running current={current} actions={actions} onChange={() => setChanging(true)} />
  }
  if (current.pending && !changing) {
    return <CodeForm current={current} actions={actions} onChange={() => setChanging(true)} />
  }
  return <AddressForm initial={current.address ?? ''} actions={actions} onSent={() => setChanging(false)} />
}

type Actions = ReturnType<typeof useForwardingActions>

function Failure({ error }: { readonly error: Error | null }) {
  return error ? (
    <MessageBar intent="error" politeness="assertive">
      <MessageBarBody>{errorMessage(error)}</MessageBarBody>
    </MessageBar>
  ) : null
}

function AddressForm({ initial, actions, onSent }: { readonly initial: string; readonly actions: Actions; readonly onSent: () => void }) {
  const styles = useStyles()
  const { t } = useI18n()
  const [address, setAddress] = useState(initial)
  const trimmed = address.trim().toLowerCase()
  const problem = trimmed !== '' && !PLAIN_ADDRESS.test(trimmed) ? t.forwarding.notAnAddress : undefined
  const busy = actions.start.isPending
  return (
    <>
      <Field label={t.forwarding.address} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input type="email" value={address} disabled={busy} onChange={(_, data) => setAddress(data.value)} />
      </Field>
      <div className={styles.actions}>
        <Button
          appearance="primary"
          disabled={busy || trimmed === '' || problem !== undefined}
          onClick={() => actions.start.mutate(trimmed, { onSuccess: onSent })}
        >
          {busy ? t.forwarding.sending : t.forwarding.sendCode}
        </Button>
      </div>
      <Failure error={actions.start.error} />
    </>
  )
}

function CodeForm({ current, actions, onChange }: { readonly current: Forwarding; readonly actions: Actions; readonly onChange: () => void }) {
  const styles = useStyles()
  const { t } = useI18n()
  const [code, setCode] = useState('')
  const problem = code !== '' && !CODE.test(code) ? t.forwarding.codeShape : undefined
  const busy = actions.verify.isPending || actions.start.isPending || actions.stop.isPending
  return (
    <>
      <Body1 role="status">{t.forwarding.codeSent(current.address ?? '')}</Body1>
      <Field label={t.forwarding.code} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input inputMode="numeric" autoComplete="one-time-code" value={code} disabled={busy} onChange={(_, data) => setCode(data.value.trim())} />
      </Field>
      <div className={styles.actions}>
        <Button appearance="primary" disabled={busy || !CODE.test(code)} onClick={() => actions.verify.mutate(code)}>
          {actions.verify.isPending ? t.forwarding.verifying : t.forwarding.verify}
        </Button>
        <Button disabled={busy} onClick={() => actions.start.mutate(current.address ?? '')}>
          {t.forwarding.newCode}
        </Button>
        <Button disabled={busy} onClick={onChange}>
          {t.forwarding.change}
        </Button>
        <Button disabled={busy} onClick={() => actions.stop.mutate()}>
          {t.forwarding.cancel}
        </Button>
      </div>
      <Failure error={actions.verify.error ?? actions.start.error ?? actions.stop.error} />
    </>
  )
}

function Running({ current, actions, onChange }: { readonly current: Forwarding; readonly actions: Actions; readonly onChange: () => void }) {
  const styles = useStyles()
  const { t } = useI18n()
  const busy = actions.stop.isPending
  return (
    <>
      <Body1 role="status">{t.forwarding.forwardingTo(current.address ?? '')}</Body1>
      <div className={styles.actions}>
        <Button disabled={busy} onClick={onChange}>
          {t.forwarding.change}
        </Button>
        <Button appearance="primary" disabled={busy} onClick={() => actions.stop.mutate()}>
          {busy ? t.forwarding.stopping : t.forwarding.stop}
        </Button>
      </div>
      <Failure error={actions.stop.error} />
    </>
  )
}
