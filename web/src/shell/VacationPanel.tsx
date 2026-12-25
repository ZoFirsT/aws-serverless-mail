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
  Switch,
  Textarea,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Dismiss24Regular } from '@fluentui/react-icons'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { VACATION_KEY, useVacation } from '../api/queries'
import type { Vacation } from '../api/types'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { dayEnd, dayStart, lastDay, startDay } from './vacationDates'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

/** The API's limits (backend/internal/api/vacation.go), checked here first. */
const MAX_SUBJECT_CHARS = 200
const MAX_TEXT_CHARS = 4000

const useStyles = makeStyles({
  // The columns may shrink below what a date box would like, or the panel is cut off at its right edge.
  body: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM, alignContent: 'start' },
  dates: { display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: tokens.spacingHorizontalM },
  date: { minWidth: 0 },
  box: { minHeight: '160px' },
  footer: { justifyContent: 'flex-start' },
})

interface Form {
  readonly enabled: boolean
  readonly subject: string
  readonly text: string
  readonly first: string
  readonly last: string
}

function formOf(v: Vacation): Form {
  return { enabled: v.enabled, subject: v.subject, text: v.text, first: startDay(v.start), last: lastDay(v.end) }
}

interface Problems {
  readonly subject?: string
  readonly text?: string
  readonly dates?: string
}

/** What the API would refuse, said before asking it. */
function problemsOf(form: Form, t: Messages): Problems {
  const subject = form.subject.trim()
  return {
    subject: /[\n\t]/.test(subject)
      ? t.vacation.oneLine
      : [...subject].length > MAX_SUBJECT_CHARS
        ? t.vacation.tooLong(MAX_SUBJECT_CHARS)
        : undefined,
    text:
      [...form.text].length > MAX_TEXT_CHARS
        ? t.vacation.tooLong(MAX_TEXT_CHARS)
        : form.enabled && form.text.trim() === ''
          ? t.vacation.textNeeded
          : undefined,
    dates: form.first && form.last && form.last < form.first ? t.vacation.endBeforeStart : undefined,
  }
}

function requestOf(form: Form) {
  return {
    enabled: form.enabled,
    subject: form.subject.trim(),
    text: form.text,
    start: form.first ? dayStart(form.first) : undefined,
    end: form.last ? dayEnd(form.last) : undefined,
  }
}

function useSaveVacation(onSaved: () => void) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (form: Form) => (await api.send<Vacation>('PUT', '/api/settings/vacation', requestOf(form))).data,
    onSuccess: (saved) => {
      client.setQueryData(VACATION_KEY, saved)
      onSaved()
    },
  })
}

interface VacationPanelProps {
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel for the automatic reply sent while the user is away (#23). */
export function VacationPanel({ open, onClose }: VacationPanelProps) {
  const vacation = useVacation()
  const { t } = useI18n()
  return (
    <OverlayDrawer position="end" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={onClose} />}>
          {t.vacation.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      {/* A fresh form each time the panel opens, from what is saved. */}
      {vacation.data ? (
        <VacationForm key={String(open)} saved={formOf(vacation.data)} onClose={onClose} />
      ) : (
        <DrawerBody>
          {vacation.isError && (
            <MessageBar intent="error">
              <MessageBarBody>{errorMessage(vacation.error, t.errors)}</MessageBarBody>
            </MessageBar>
          )}
        </DrawerBody>
      )}
    </OverlayDrawer>
  )
}

interface VacationFormProps {
  readonly saved: Form
  readonly onClose: () => void
}

function VacationForm({ saved, onClose }: VacationFormProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [form, setForm] = useState(saved)
  const save = useSaveVacation(onClose)
  const problems = problemsOf(form, t)
  const blocked = Object.values(problems).some(Boolean)
  const edit = (change: Partial<Form>) => setForm((previous) => ({ ...previous, ...change }))
  const busy = save.isPending

  return (
    <>
      <DrawerBody className={styles.body}>
        <Field hint={t.vacation.hint}>
          <Switch label={t.vacation.on} checked={form.enabled} disabled={busy} onChange={(_, data) => edit({ enabled: data.checked })} />
        </Field>
        <Field
          label={t.vacation.subject}
          hint={t.vacation.subjectHint}
          validationState={problems.subject ? 'error' : 'none'}
          validationMessage={problems.subject}
        >
          <Input value={form.subject} disabled={busy} onChange={(_, data) => edit({ subject: data.value })} />
        </Field>
        <Field label={t.vacation.text} validationState={problems.text ? 'error' : 'none'} validationMessage={problems.text}>
          <Textarea className={styles.box} value={form.text} disabled={busy} resize="vertical" onChange={(_, data) => edit({ text: data.value })} />
        </Field>
        <div className={styles.dates}>
          <Field label={t.vacation.start}>
            <Input className={styles.date} type="date" value={form.first} disabled={busy} onChange={(_, data) => edit({ first: data.value })} />
          </Field>
          <Field label={t.vacation.end} validationState={problems.dates ? 'error' : 'none'} validationMessage={problems.dates}>
            <Input className={styles.date} type="date" value={form.last} min={form.first || undefined} disabled={busy} onChange={(_, data) => edit({ last: data.value })} />
          </Field>
        </div>
        <Field hint={t.vacation.datesHint} />
        {save.isError && (
          <MessageBar intent="error" politeness="assertive">
            <MessageBarBody>{errorMessage(save.error, t.errors)}</MessageBarBody>
          </MessageBar>
        )}
      </DrawerBody>
      <DrawerFooter className={styles.footer}>
        <Button appearance="primary" disabled={busy || blocked} onClick={() => save.mutate(form)}>
          {busy ? t.common.saving : t.common.save}
        </Button>
        <Button onClick={onClose}>{t.common.cancel}</Button>
      </DrawerFooter>
    </>
  )
}
