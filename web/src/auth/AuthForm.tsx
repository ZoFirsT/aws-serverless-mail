import { makeStyles, tokens } from '@fluentui/react-components'
import type { FormEvent, ReactNode } from 'react'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  form: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalL },
})

interface AuthFormProps {
  readonly title: string
  readonly onSubmit: () => void
  readonly children: ReactNode
}

/** One step of signing in: a titled form, so Enter submits it. */
export function AuthForm({ title, onSubmit, children }: AuthFormProps) {
  const styles = useStyles()
  const ui = useUiStyles()
  function submit(event: FormEvent): void {
    event.preventDefault()
    onSubmit()
  }
  return (
    <form className={styles.form} onSubmit={submit} aria-label={title}>
      <h2 className={ui.title}>{title}</h2>
      {children}
    </form>
  )
}
