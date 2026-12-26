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
  Spinner,
  Subtitle2,
  Switch,
  Text,
  Textarea,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Dismiss24Regular } from '@fluentui/react-icons'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { DEVICES_PATH, NOTIFICATIONS_KEY, NOTIFICATIONS_PATH, useNotifications } from '../api/queries'
import type { NotificationDevice, NotificationRules, Notifications } from '../api/types'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { askPermission, pushSupport, subscribe, thisDeviceId, unsubscribe } from '../push'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

const THIS_DEVICE_KEY = ['this-device'] as const

/** The API's limit and rule (backend/internal/api/notifications.go), checked here first. */
const MAX_SENDERS = 50
const SENDER = /^[^\s@<>",;]*@[^\s@<>",;.]+(\.[^\s@<>",;.]+)+$/
const USUAL_NIGHT = { from: '22:00', to: '07:00' }

const useStyles = makeStyles({
  body: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL, alignContent: 'start' },
  section: {
    display: 'grid',
    gap: tokens.spacingVerticalS,
    padding: tokens.spacingHorizontalL,
    borderRadius: tokens.borderRadiusXLarge,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
  },
  steps: { margin: 0, paddingInlineStart: tokens.spacingHorizontalXL },
  devices: { display: 'grid', gap: tokens.spacingVerticalXS, listStyleType: 'none', margin: 0, padding: 0 },
  device: { display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: tokens.spacingHorizontalM },
  times: { display: 'grid', gridTemplateColumns: '1fr 1fr', gap: tokens.spacingHorizontalM },
  footer: { justifyContent: 'flex-start' },
})

interface NotificationsPanelProps {
  readonly userId: string
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel for notifications of new mail: on which devices, and of which mail (#28). */
export function NotificationsPanel({ userId, open, onClose }: NotificationsPanelProps) {
  const { t } = useI18n()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.notifications.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      {open && <SavedNotifications userId={userId} onClose={onClose} />}
    </OverlayDrawer>
  )
}

/** A fresh form each time the panel opens, from what is saved now: another browser may have changed it. */
function SavedNotifications({ userId, onClose }: Omit<NotificationsPanelProps, 'open'>) {
  const notifications = useNotifications()
  const { t } = useI18n()
  if (!notifications.isFetchedAfterMount) {
    return (
      <DrawerBody>
        <Spinner size="small" label={t.notifications.loading} />
      </DrawerBody>
    )
  }
  if (!notifications.data) {
    return <DrawerBody>{notifications.isError && <ErrorBar error={notifications.error} />}</DrawerBody>
  }
  return <NotificationsForm userId={userId} saved={notifications.data} onClose={onClose} />
}

function ErrorBar({ error }: { readonly error: unknown }) {
  const { t } = useI18n()
  return (
    <MessageBar intent="error" politeness="assertive">
      <MessageBarBody>{errorMessage(error, t.errors)}</MessageBarBody>
    </MessageBar>
  )
}

interface Form {
  readonly hideSubject: boolean
  readonly senders: string
  readonly quiet: boolean
  readonly from: string
  readonly to: string
}

function formOf({ hideSubject, onlyFrom, quiet }: NotificationRules): Form {
  return { hideSubject, senders: onlyFrom.join('\n'), quiet: quiet !== null, ...USUAL_NIGHT, ...(quiet && { from: quiet.from, to: quiet.to }) }
}

const sendersOf = (form: Form) => form.senders.split(/[\s,;]+/).filter(Boolean)

/** What the API would refuse, said before asking it. */
function problemsOf(form: Form, t: Messages): { readonly senders?: string; readonly quiet?: string } {
  const senders = sendersOf(form)
  const wrong = senders.find((sender) => !SENDER.test(sender))
  return {
    senders: wrong ? t.notifications.notASender(wrong) : senders.length > MAX_SENDERS ? t.notifications.tooManySenders(MAX_SENDERS) : undefined,
    quiet: form.quiet && (!form.from || !form.to || form.from === form.to) ? t.notifications.quietTimes : undefined,
  }
}

function useSaveRules(zone: string, onSaved: () => void) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (form: Form) => {
      const rules: NotificationRules = {
        hideSubject: form.hideSubject,
        onlyFrom: sendersOf(form),
        quiet: form.quiet ? { from: form.from, to: form.to, zone } : null,
      }
      return (await api.send<NotificationRules>('PUT', NOTIFICATIONS_PATH, rules)).data
    },
    onSuccess: (saved) => {
      client.setQueryData<Notifications>(NOTIFICATIONS_KEY, (old) => old && { ...old, ...saved })
      onSaved()
    },
  })
}

interface NotificationsFormProps {
  readonly userId: string
  readonly saved: Notifications
  readonly onClose: () => void
}

function NotificationsForm({ userId, saved, onClose }: NotificationsFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [form, setForm] = useState(() => formOf(saved))
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  const save = useSaveRules(zone, onClose)
  const problems = problemsOf(form, t)
  const edit = (change: Partial<Form>) => setForm((previous) => ({ ...previous, ...change }))
  const busy = save.isPending
  const rulesId = useId()

  return (
    <>
      <DrawerBody className={styles.body}>
        <Devices userId={userId} saved={saved} />
        <section className={styles.section} aria-labelledby={rulesId}>
          <Subtitle2 as="h3" id={rulesId}>
            {t.notifications.rules}
          </Subtitle2>
          <Field hint={t.notifications.hideHint}>
            <Switch
              label={t.notifications.hide}
              checked={form.hideSubject}
              disabled={busy}
              onChange={(_, data) => edit({ hideSubject: data.checked })}
            />
          </Field>
          <Field
            label={t.notifications.onlyFrom}
            hint={t.notifications.onlyFromHint}
            validationState={problems.senders ? 'error' : 'none'}
            validationMessage={problems.senders}
          >
            <Textarea
              value={form.senders}
              disabled={busy}
              resize="vertical"
              spellCheck={false}
              onChange={(_, data) => edit({ senders: data.value })}
            />
          </Field>
          <Field hint={t.notifications.quietHint(zone)}>
            <Switch label={t.notifications.quiet} checked={form.quiet} disabled={busy} onChange={(_, data) => edit({ quiet: data.checked })} />
          </Field>
          {form.quiet && (
            <div className={styles.times}>
              <Field label={t.notifications.quietFrom} validationState={problems.quiet ? 'error' : 'none'} validationMessage={problems.quiet}>
                <Input type="time" value={form.from} disabled={busy} onChange={(_, data) => edit({ from: data.value })} />
              </Field>
              <Field label={t.notifications.quietTo}>
                <Input type="time" value={form.to} disabled={busy} onChange={(_, data) => edit({ to: data.value })} />
              </Field>
            </div>
          )}
        </section>
        {save.isError && <ErrorBar error={save.error} />}
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button appearance="primary" disabled={busy || Object.values(problems).some(Boolean)} onClick={() => save.mutate(form)}>
          {busy ? t.common.saving : t.common.save}
        </Button>
        <Button onClick={onClose}>{t.common.cancel}</Button>
      </DrawerFooter>
    </>
  )
}

/** Turns notifications on or off for a device at once, without Save. */
function useDeviceChanges(userId: string, publicKey: string) {
  const api = useApi()
  const client = useQueryClient()
  const onSettled = () =>
    Promise.all([client.invalidateQueries({ queryKey: NOTIFICATIONS_KEY }), client.invalidateQueries({ queryKey: THIS_DEVICE_KEY })])
  const add = useMutation({
    mutationFn: async (allowed: Promise<boolean>) => {
      if (!(await allowed)) {
        return
      }
      const device = await subscribe(publicKey, userId)
      try {
        await api.send('POST', DEVICES_PATH, device)
      } catch (error) {
        await unsubscribe()
        throw error
      }
    },
    onSettled,
  })
  const remove = useMutation({
    mutationFn: async ({ id, here }: { readonly id: string; readonly here: boolean }) => {
      if (here) {
        await unsubscribe()
      }
      await api.send('DELETE', `${DEVICES_PATH}/${encodeURIComponent(id)}`)
    },
    onSettled,
  })
  return { add, remove }
}

function Devices({ userId, saved }: { readonly userId: string; readonly saved: Notifications }) {
  const styles = useStyles()
  const { t, locale } = useI18n()
  const headingId = useId()
  const thisDevice = useQuery({ queryKey: THIS_DEVICE_KEY, queryFn: thisDeviceId, staleTime: 0 })
  const { add, remove } = useDeviceChanges(userId, saved.publicKey)
  const here = saved.devices.find(({ id }) => id === thisDevice.data)
  const others = saved.devices.filter((device) => device !== here)
  const busy = add.isPending || remove.isPending
  const support = pushSupport()
  const failed = add.error ?? remove.error

  return (
    <section className={styles.section} aria-labelledby={headingId}>
      <Subtitle2 as="h3" id={headingId}>
        {t.notifications.devices}
      </Subtitle2>
      {(support === 'ready' || support === 'blocked') && (
        <Field
          hint={t.notifications.hint}
          validationState={support === 'blocked' ? 'error' : 'none'}
          validationMessage={support === 'blocked' ? t.notifications.blocked : undefined}
        >
          <Switch
            label={t.notifications.here}
            checked={here !== undefined}
            disabled={busy || thisDevice.isPending}
            onChange={() => (here ? remove.mutate({ id: here.id, here: true }) : add.mutate(askPermission()))}
          />
        </Field>
      )}
      {support === 'install' && (
        <>
          <Text>{t.notifications.install}</Text>
          <ol className={styles.steps}>
            {t.notifications.installSteps.map((step) => (
              <li key={step}>
                <Text>{step}</Text>
              </li>
            ))}
          </ol>
        </>
      )}
      {support === 'none' && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.notifications.none}</MessageBarBody>
        </MessageBar>
      )}
      {others.length > 0 && (
        <ul className={styles.devices} aria-label={t.notifications.others}>
          {others.map((device) => (
            <li key={device.id} className={styles.device}>
              <Text>{describe(device, t, locale)}</Text>
              <Button
                size="small"
                aria-label={t.notifications.removeDevice(device.name)}
                disabled={busy}
                onClick={() => remove.mutate({ id: device.id, here: false })}
              >
                {t.notifications.remove}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {failed && <ErrorBar error={failed} />}
    </section>
  )
}

function describe({ name, addedAt }: NotificationDevice, t: Messages, locale: string): string {
  return t.notifications.device(name, new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(new Date(addedAt)))
}
