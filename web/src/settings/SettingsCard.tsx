import { Body1, Button, Caption1, makeStyles, tokens } from '@fluentui/react-components'
import { CheckmarkCircle16Filled } from '@fluentui/react-icons'
import { type FormEvent, type ReactNode, useId, useRef } from 'react'
import { radius } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useUnsaved } from './unsaved'

const useStyles = makeStyles({
  card: {
    margin: 0,
    backgroundColor: tokens.colorNeutralBackground1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
    // Focus rests here after Save and Discard; it is not a control, so it gets no ring.
    outlineStyle: 'none',
    ':focus-visible': { outlineStyle: 'none' },
  },
  // A column that may shrink, so a long notice or address wraps inside the card.
  body: {
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr)',
    gap: tokens.spacingVerticalM,
    padding: tokens.spacingHorizontalXXL,
    [NARROW_MEDIA]: { padding: tokens.spacingHorizontalL },
  },
  head: { display: 'grid', gap: tokens.spacingVerticalXXS },
  title: { margin: 0, fontSize: tokens.fontSizeBase400, fontWeight: tokens.fontWeightSemibold, lineHeight: tokens.lineHeightBase500 },
  muted: { color: tokens.colorNeutralForeground3 },
  // The card's own actions, set off by a hairline.
  foot: {
    display: 'flex',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: tokens.spacingHorizontalS,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalXXL}`,
    borderTop: `1px solid ${tokens.colorNeutralStroke2}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}` },
  },
  saved: { display: 'inline-flex', alignItems: 'center', gap: tokens.spacingHorizontalXS, color: tokens.colorStatusSuccessForeground1 },
})

/** A card whose changes wait for Save. */
export interface CardForm {
  readonly dirty: boolean
  /** What is saved needs saving again, though nothing was typed. */
  readonly outdated?: boolean
  readonly saving: boolean
  /** The last save went through. */
  readonly saved: boolean
  /** False while what is typed would be refused, or nothing has loaded. */
  readonly valid: boolean
  readonly onSave: () => void
  readonly onDiscard: () => void
}

interface SettingsCardProps {
  /** Left out where the page's own title says it all; then label names the card. */
  readonly title?: string
  readonly label?: string
  readonly description?: ReactNode
  readonly form?: CardForm
  readonly children: ReactNode
}

/** One group of settings: its heading, its controls, and Save where they need it. */
export function SettingsCard({ title, label, description, form, children }: SettingsCardProps) {
  const styles = useStyles()
  const headingId = useId()
  const named = title ? { 'aria-labelledby': headingId } : { 'aria-label': label }
  const inside = (
    <div className={styles.body}>
      {(title || description) && (
        <div className={styles.head}>
          {title && (
            <h2 id={headingId} className={styles.title}>
              {title}
            </h2>
          )}
          {description && <Caption1 className={styles.muted}>{description}</Caption1>}
        </div>
      )}
      {children}
    </div>
  )
  if (!form) {
    return (
      <section className={styles.card} {...named}>
        {inside}
      </section>
    )
  }
  return (
    <FormCard form={form} named={named}>
      {inside}
    </FormCard>
  )
}

interface FormCardProps {
  readonly form: CardForm
  readonly named: { readonly 'aria-label'?: string; readonly 'aria-labelledby'?: string }
  readonly children: ReactNode
}

function FormCard({ form, named, children }: FormCardProps) {
  const styles = useStyles()
  const { t } = useI18n()
  useUnsaved(form.dirty)
  const ready = (form.dirty || form.outdated === true) && form.valid && !form.saving
  const card = useRef<HTMLFormElement>(null)
  // Save and Discard go away or grey out once used: the keyboard stays on the card.
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (ready) {
      card.current?.focus()
      form.onSave()
    }
  }
  const discard = () => {
    card.current?.focus()
    form.onDiscard()
  }
  return (
    <form ref={card} tabIndex={-1} className={styles.card} onSubmit={submit} noValidate {...named}>
      {children}
      <div className={styles.foot}>
        <Button appearance="primary" type="submit" disabled={!ready}>
          {form.saving ? t.common.saving : t.common.save}
        </Button>
        {form.dirty && (
          <Button disabled={form.saving} onClick={discard}>
            {t.settings.discard}
          </Button>
        )}
        <span role="status">
          {form.saved && !form.dirty && (
            <Body1 className={styles.saved}>
              <CheckmarkCircle16Filled aria-hidden />
              {t.settings.saved}
            </Body1>
          )}
        </span>
      </div>
    </form>
  )
}
