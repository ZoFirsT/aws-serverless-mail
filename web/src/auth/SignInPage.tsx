import {
  Button,
  Card,
  Field,
  Input,
  Link,
  MessageBar,
  MessageBarBody,
  Subtitle2,
  Text,
  Title2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { type FormEvent, type ReactNode, useId, useState } from 'react'
import { describeAuthError } from './errors'
import { TotpSetup } from './TotpSetup'
import type { AuthService, SignInStep } from './types'
import { useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  page: {
    minHeight: '100vh',
    display: 'grid',
    placeItems: 'center',
    backgroundColor: tokens.colorNeutralBackground2,
    padding: tokens.spacingHorizontalL,
  },
  card: { width: 'min(400px, 100%)', padding: tokens.spacingHorizontalXXL },
  form: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalL },
})

type Stage = { readonly kind: 'credentials' } | Exclude<SignInStep, { kind: 'done' } | { kind: 'unsupported' }>


interface SignInPageProps {
  readonly auth: AuthService
  readonly onSignedIn: () => void
}

/** Email and password, then whatever Cognito asks next: a new password or a TOTP code. */
export function SignInPage({ auth, onSignedIn }: SignInPageProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const [stage, setStage] = useState<Stage>({ kind: 'credentials' })
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  async function advance(action: () => Promise<SignInStep>): Promise<void> {
    setBusy(true)
    setError(undefined)
    try {
      const step = await action()
      if (step.kind === 'done') {
        onSignedIn()
      } else if (step.kind === 'unsupported') {
        setError(t.signIn.unsupported)
      } else {
        setStage(step)
      }
    } catch (e) {
      // Cognito's sign-in session lasts a few minutes; once it is gone only a fresh start works.
      if (stage.kind !== 'credentials' && e instanceof Error && e.name === 'NotAuthorizedException') {
        setStage({ kind: 'credentials' })
        setError(t.signIn.tookTooLong)
      } else {
        setError(describeAuthError(e, t.auth))
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <main className={styles.page}>
      <Card className={styles.card}>
        <Title2 as="h1">Serverless Mail</Title2>
        {stage.kind === 'credentials' && (
          <CredentialsForm busy={busy} onSubmit={(e, p) => advance(() => auth.signIn(e, p))} />
        )}
        {stage.kind === 'newPassword' && (
          <NewPasswordForm busy={busy} onMismatch={setError} onSubmit={(p) => advance(() => auth.confirmNewPassword(p))} />
        )}
        {stage.kind === 'totp' && <TotpForm busy={busy} onSubmit={(c) => advance(() => auth.confirmTotp(c))} />}
        {stage.kind === 'totpSetup' && (
          <>
            <Subtitle2 as="h2">{t.auth.setupForm}</Subtitle2>
            <TotpSetup setup={stage.setup} busy={busy} onVerify={(c) => advance(() => auth.confirmTotp(c))} />
          </>
        )}
        {/* Always mounted, so screen readers announce the message when it appears. */}
        <div role="alert">
          {error && (
            <MessageBar intent="error">
              <MessageBarBody>{error}</MessageBarBody>
            </MessageBar>
          )}
        </div>
      </Card>
    </main>
  )
}

function Form({ title, onSubmit, children }: { title: string; onSubmit: () => void; children: ReactNode }) {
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

function CredentialsForm({ busy, onSubmit }: { busy: boolean; onSubmit: (email: string, password: string) => void }) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [helpOpen, setHelpOpen] = useState(false)
  const helpId = useId()
  const { t } = useI18n()
  return (
    <Form title={t.signIn.title} onSubmit={() => onSubmit(email, password)}>
      <Field label={t.signIn.email}>
        <Input type="email" autoComplete="username" required value={email} onChange={(_, d) => setEmail(d.value)} />
      </Field>
      <Field label={t.signIn.password}>
        <Input
          type="password"
          autoComplete="current-password"
          required
          value={password}
          onChange={(_, d) => setPassword(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        {t.signIn.submit}
      </Button>
      <Link as="button" type="button" aria-expanded={helpOpen} aria-controls={helpId} onClick={() => setHelpOpen((shown) => !shown)}>
        {t.signIn.forgot}
      </Link>
      <div id={helpId}>{helpOpen && <Text>{t.signIn.forgotHelp}</Text>}</div>
    </Form>
  )
}

interface NewPasswordFormProps {
  readonly busy: boolean
  readonly onMismatch: (message: string) => void
  readonly onSubmit: (password: string) => void
}

function NewPasswordForm({ busy, onMismatch, onSubmit }: NewPasswordFormProps) {
  const [password, setPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const { t } = useI18n()
  function submit(): void {
    if (password !== confirmation) {
      onMismatch(t.signIn.mismatch)
      return
    }
    onSubmit(password)
  }
  return (
    <Form title={t.signIn.newPasswordTitle} onSubmit={submit}>
      <Text>{t.signIn.passwordRules}</Text>
      <Field label={t.signIn.newPassword}>
        <Input type="password" autoComplete="new-password" required value={password} onChange={(_, d) => setPassword(d.value)} />
      </Field>
      <Field label={t.signIn.confirmPassword}>
        <Input
          type="password"
          autoComplete="new-password"
          required
          value={confirmation}
          onChange={(_, d) => setConfirmation(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        {t.signIn.setPassword}
      </Button>
    </Form>
  )
}

function TotpForm({ busy, onSubmit }: { busy: boolean; onSubmit: (code: string) => void }) {
  const [code, setCode] = useState('')
  const { t } = useI18n()
  return (
    <Form title={t.signIn.totpTitle} onSubmit={() => onSubmit(code.trim())}>
      <Field label={t.auth.code}>
        <Input
          autoComplete="one-time-code"
          inputMode="numeric"
          pattern="[0-9]{6}"
          maxLength={6}
          required
          value={code}
          onChange={(_, d) => setCode(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        {t.signIn.verify}
      </Button>
    </Form>
  )
}
