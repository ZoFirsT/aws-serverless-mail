import { Subtitle2, makeStyles, tokens } from '@fluentui/react-components'
import type { FormEvent, ReactNode } from 'react'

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
  function submit(event: FormEvent): void {
    event.preventDefault()
    onSubmit()
  }
  return (
    <form className={styles.form} onSubmit={submit} aria-label={title}>
      <Subtitle2 as="h2">{title}</Subtitle2>
      {children}
    </form>
  )
}
