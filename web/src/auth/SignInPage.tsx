import {
  Button,
  Card,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
  Subtitle2,
  Text,
  Title2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { type FormEvent, type ReactNode, useState } from 'react'
import { describeAuthError } from './errors'
import { TotpSetup } from './TotpSetup'
import type { AuthService, SignInStep } from './types'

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

const UNSUPPORTED = 'This sign-in step is not supported yet. Contact your administrator.'

interface SignInPageProps {
  readonly auth: AuthService
  readonly onSignedIn: () => void
}

/** Email and password, then whatever Cognito asks next: a new password or a TOTP code. */
export function SignInPage({ auth, onSignedIn }: SignInPageProps) {
  const styles = useStyles()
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
        setError(UNSUPPORTED)
      } else {
        setStage(step)
      }
    } catch (e) {
      // Cognito's sign-in session lasts a few minutes; once it is gone only a fresh start works.
      if (stage.kind !== 'credentials' && e instanceof Error && e.name === 'NotAuthorizedException') {
        setStage({ kind: 'credentials' })
        setError('The sign-in took too long. Sign in again.')
      } else {
        setError(describeAuthError(e))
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
            <Subtitle2 as="h2">Set up two-step verification</Subtitle2>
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
  return (
    <Form title="Sign in" onSubmit={() => onSubmit(email, password)}>
      <Field label="Email">
        <Input type="email" autoComplete="username" required value={email} onChange={(_, d) => setEmail(d.value)} />
      </Field>
      <Field label="Password">
        <Input
          type="password"
          autoComplete="current-password"
          required
          value={password}
          onChange={(_, d) => setPassword(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        Sign in
      </Button>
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
  function submit(): void {
    if (password !== confirmation) {
      onMismatch('The passwords do not match.')
      return
    }
    onSubmit(password)
  }
  return (
    <Form title="Choose a new password" onSubmit={submit}>
      <Text>At least 12 characters, with upper and lower case letters and a number.</Text>
      <Field label="New password">
        <Input type="password" autoComplete="new-password" required value={password} onChange={(_, d) => setPassword(d.value)} />
      </Field>
      <Field label="Confirm new password">
        <Input
          type="password"
          autoComplete="new-password"
          required
          value={confirmation}
          onChange={(_, d) => setConfirmation(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        Set password
      </Button>
    </Form>
  )
}

function TotpForm({ busy, onSubmit }: { busy: boolean; onSubmit: (code: string) => void }) {
  const [code, setCode] = useState('')
  return (
    <Form title="Two-step verification" onSubmit={() => onSubmit(code.trim())}>
      <Field label="Code from your authenticator app">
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
        Verify
      </Button>
    </Form>
  )
}
