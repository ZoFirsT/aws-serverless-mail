import { Field, Input, Link, makeStyles, tokens } from '@fluentui/react-components'
import { useRef, useState } from 'react'
import { TOUCH_MEDIA } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'

export type CopyField = 'cc' | 'bcc'

const useStyles = makeStyles({
  // Sits close under the field above it: it belongs to the recipients, not to the subject.
  add: {
    display: 'flex',
    flexWrap: 'wrap',
    flexShrink: 0,
    columnGap: tokens.spacingHorizontalL,
    // In the column of the fields, past their names (ComposeDrawer's row).
    paddingLeft: `calc(80px + ${tokens.spacingHorizontalM})`,
    '@media (max-width: 480px)': { paddingLeft: `calc(64px + ${tokens.spacingHorizontalM})` },
    fontSize: tokens.fontSizeBase200,
    // Tall enough to tap (WCAG 2.5.8).
    '& > button': { minHeight: '24px', [TOUCH_MEDIA]: { minHeight: '32px' } },
  },
  row: { gridTemplateColumns: '80px minmax(0, 1fr)', flexShrink: 0, '@media (max-width: 480px)': { gridTemplateColumns: '64px minmax(0, 1fr)' } },
})

interface CopyFieldsProps {
  readonly cc: string
  readonly bcc: string
  readonly onChange: (field: CopyField) => (event: unknown, data: { value: string }) => void
}

/**
 * Cc and Bcc. Most messages need neither, so each waits behind a button until
 * it is asked for. One that already names someone (a reply to all, a saved
 * draft) is there from the start, and a field that was opened stays open, so
 * nobody is ever sent a copy the writer cannot see.
 */
export function CopyFields({ cc, bcc, onChange }: CopyFieldsProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const words = t.compose
  const [shown, setShown] = useState({ cc: cc.trim() !== '', bcc: bcc.trim() !== '' })
  // The field that was just asked for takes focus as it appears.
  const asked = useRef<CopyField | undefined>(undefined)
  const add = (field: CopyField) => () => {
    asked.current = field
    setShown((s) => ({ ...s, [field]: true }))
  }
  const focusWhenAsked = (field: CopyField) => (input: HTMLInputElement | null) => {
    if (input && asked.current === field) {
      asked.current = undefined
      input.focus()
    }
  }

  return (
    <>
      {shown.cc && (
        <Field className={styles.row} orientation="horizontal" label={words.cc}>
          <Input appearance="underline" ref={focusWhenAsked('cc')} value={cc} onChange={onChange('cc')} autoComplete="off" spellCheck={false} />
        </Field>
      )}
      {shown.bcc && (
        <Field className={styles.row} orientation="horizontal" label={words.bcc} hint={words.bccHint}>
          <Input appearance="underline" ref={focusWhenAsked('bcc')} value={bcc} onChange={onChange('bcc')} autoComplete="off" spellCheck={false} />
        </Field>
      )}
      {(!shown.cc || !shown.bcc) && (
        <div className={styles.add}>
          {!shown.cc && (
            <Link as="button" onClick={add('cc')}>
              {words.addCc}
            </Link>
          )}
          {!shown.bcc && (
            <Link as="button" onClick={add('bcc')}>
              {words.addBcc}
            </Link>
          )}
        </div>
      )}
    </>
  )
}
