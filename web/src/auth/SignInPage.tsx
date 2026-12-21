import {
  Button,
  Field,
  Input,
  Link,
  MessageBar,
  MessageBarBody,
  Subtitle1,
  Text,
  Title3,
  mergeClasses,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { useRef, useState } from 'react'
import { ApiError, errorMessage } from '../api/client'
import { AuthForm } from './AuthForm'
import { describeAuthError } from './errors'
import type { PasswordRecovery } from './recovery'
import { AskAdmin, ForgotForm, RecoveryCodeForm } from './RecoveryForms'
import { TotpSetup } from './TotpSetup'
import type { AuthService, SignInStep } from './types'
import { useFocusOnMount } from './useFocusOnMount'
import { useI18n } from '../i18n/useI18n'
import { radius, size } from '../design/tokens'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { Logo } from '../ui/Logo'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  // The page scrolls by itself (the body does not), so a tall step is never cut off on a short screen.
  page: {
    boxSizing: 'border-box',
    // dvh leaves out a phone browser's own bars; the first value is for browsers without it.
    height: ['100vh', '100dvh'],
    overflowY: 'auto',
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    backgroundColor: tokens.colorNeutralBackground2,
    padding: `${tokens.spacingVerticalXXXL} ${tokens.spacingHorizontalL}`,
  },
  // Kept a little above the middle, where the eye lands first; the auto margins give way when the step is tall.
  column: {
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    gap: tokens.spacingVerticalXL,
    width: `min(${size.formCard}, 100%)`,
    marginTop: 'auto',
    marginBottom: 'auto',
    paddingBottom: tokens.spacingVerticalXXXL,
  },
  brand: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM },
  card: {
    boxSizing: 'border-box',
    width: '100%',
    display: 'flex',
    flexDirection: 'column',
    gap: tokens.spacingVerticalL,
    padding: tokens.spacingHorizontalXXL,
    // A card on every screen: the page keeps its margins around it.
    [NARROW_MEDIA]: { borderRadius: radius.surface, boxShadow: tokens.shadow4 },
  },
})

type Stage =
  /** `email`: what someone who comes back to this form had typed. */
  | { readonly kind: 'credentials'; readonly email?: string }
  /** Someone forgot the password: first the address, then the code mailed for it. */
  | { readonly kind: 'forgot' | 'recoveryCode'; readonly email: string }
  | Exclude<SignInStep, { kind: 'done' } | { kind: 'unsupported' }>

/** The stages in which Cognito waits for an answer, in a session that lasts a few minutes. */
const IN_SESSION: ReadonlySet<Stage['kind']> = new Set(['newPassword', 'totp', 'totpSetup'])

/** A code taken for a temporary password, which nobody sees. */
interface Redeemed {
  readonly email: string
  readonly code: string
  readonly password: string
}

function isRefused(error: unknown): boolean {
  return error instanceof Error && error.name === 'NotAuthorizedException'
}

interface SignInPageProps {
  readonly auth: AuthService
  /** Unset where the platform has no password recovery. */
  readonly recovery?: PasswordRecovery
  readonly onSignedIn: () => void
}

/**
 * Email and password, then whatever Cognito asks next: a new password or a
 * TOTP code. A forgotten password takes a code from the recovery address for a
 * temporary one, and goes on from there as any sign-in.
 */
export function SignInPage({ auth, recovery, onSignedIn }: SignInPageProps) {
  const styles = useStyles()
  const ui = useUiStyles()
  const { t } = useI18n()
  const [stage, setStage] = useState<Stage>({ kind: 'credentials' })
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  // A code works once, so its password is kept until it has been replaced.
  const redeemed = useRef<Redeemed>(undefined)

  function goTo(next: Stage): void {
    setError(undefined)
    setStage(next)
  }

  /** Runs one request, shows its failure, and says whether it went through. */
  async function attempt(action: () => Promise<void>): Promise<boolean> {
    setBusy(true)
    setError(undefined)
    try {
      await action()
      return true
    } catch (e) {
      showFailure(e)
      return false
    } finally {
      setBusy(false)
    }
  }

  function showFailure(e: unknown): void {
    const temporary = redeemed.current
    // Once Cognito's sign-in session is gone only a fresh start works.
    if (stage.kind === 'newPassword' && temporary && isRefused(e)) {
      redeemed.current = undefined
      setStage({ kind: 'forgot', email: temporary.email })
      setError(t.signIn.codeTookTooLong)
    } else if (IN_SESSION.has(stage.kind) && isRefused(e)) {
      setStage({ kind: 'credentials' })
      setError(t.signIn.tookTooLong)
    } else if (stage.kind === 'recoveryCode' && isRefused(e)) {
      redeemed.current = undefined
      setError(t.errors.codes.recovery_failed)
    } else {
      setError(e instanceof ApiError ? errorMessage(e, t.errors) : describeAuthError(e, t.auth))
    }
  }

  async function advance(action: () => Promise<SignInStep>): Promise<void> {
    await attempt(async () => {
      const step = await action()
      if (step.kind === 'done') {
        onSignedIn()
      } else if (step.kind === 'unsupported') {
        setError(t.signIn.unsupported)
      } else {
        setStage(step)
      }
    })
  }

  async function requestCode(service: PasswordRecovery, email: string): Promise<void> {
    await attempt(async () => {
      await service.requestCode(email)
      setStage({ kind: 'recoveryCode', email })
    })
  }

  /** Signs in with the temporary password a code stands for; the same code again only signs in again. */
  async function signInWithCode(service: PasswordRecovery, email: string, code: string): Promise<SignInStep> {
    if (redeemed.current?.email !== email || redeemed.current.code !== code) {
      redeemed.current = { email, code, password: await service.redeem(email, code) }
    }
    return auth.signIn(email, redeemed.current.password)
  }

  return (
    <main className={styles.page}>
      <div className={styles.column}>
        <div className={styles.brand}>
          <Logo size={40} />
          <Title3 as="h1">{t.shell.product}</Title3>
        </div>
        <div className={mergeClasses(ui.surface, styles.card)}>
          {stage.kind === 'credentials' && (
            <CredentialsForm
              busy={busy}
              typedEmail={stage.email}
              onSubmit={(e, p) => advance(() => auth.signIn(e, p))}
              onForgot={(email) => goTo({ kind: 'forgot', email })}
            />
          )}
          {stage.kind === 'forgot' && !recovery && <AskAdmin onBack={() => goTo({ kind: 'credentials', email: stage.email })} />}
          {stage.kind === 'forgot' && recovery && (
            <ForgotForm
              busy={busy}
              initialEmail={stage.email}
              onSubmit={(email) => void requestCode(recovery, email)}
              onBack={(email) => goTo({ kind: 'credentials', email })}
            />
          )}
          {stage.kind === 'recoveryCode' && recovery && (
            <RecoveryCodeForm
              busy={busy}
              email={stage.email}
              onSubmit={(code) => advance(() => signInWithCode(recovery, stage.email, code))}
              onNewCode={() => attempt(() => recovery.requestCode(stage.email))}
              onBack={() => goTo({ kind: 'credentials', email: stage.email })}
            />
          )}
          {stage.kind === 'newPassword' && (
            <NewPasswordForm busy={busy} onMismatch={setError} onSubmit={(p) => advance(() => auth.confirmNewPassword(p))} />
          )}
          {stage.kind === 'totp' && <TotpForm busy={busy} onSubmit={(c) => advance(() => auth.confirmTotp(c))} />}
          {stage.kind === 'totpSetup' && (
            <>
              <Subtitle1 as="h2">{t.auth.setupForm}</Subtitle1>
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
        </div>
      </div>
    </main>
  )
}

interface CredentialsFormProps {
  readonly busy: boolean
  /** Set when the form comes back after another one. */
  readonly typedEmail: string | undefined
  readonly onSubmit: (email: string, password: string) => void
  readonly onForgot: (email: string) => void
}

function CredentialsForm({ busy, typedEmail, onSubmit, onForgot }: CredentialsFormProps) {
  const [email, setEmail] = useState(typedEmail ?? '')
  const input = useFocusOnMount(typedEmail !== undefined)
  const [password, setPassword] = useState('')
  const { t } = useI18n()
  return (
    <AuthForm title={t.signIn.title} onSubmit={() => onSubmit(email, password)}>
      <Field label={t.signIn.email}>
        <Input ref={input} type="email" autoComplete="username" required value={email} onChange={(_, d) => setEmail(d.value)} />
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
      <Link as="button" type="button" onClick={() => onForgot(email)}>
        {t.signIn.forgot}
      </Link>
    </AuthForm>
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
  const input = useFocusOnMount()
  const { t } = useI18n()
  function submit(): void {
    if (password !== confirmation) {
      onMismatch(t.signIn.mismatch)
      return
    }
    onSubmit(password)
  }
  return (
    <AuthForm title={t.signIn.newPasswordTitle} onSubmit={submit}>
      <Text>{t.signIn.passwordRules}</Text>
      <Field label={t.signIn.newPassword}>
        <Input
          ref={input}
          type="password"
          autoComplete="new-password"
          required
          value={password}
          onChange={(_, d) => setPassword(d.value)}
        />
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
    </AuthForm>
  )
}

function TotpForm({ busy, onSubmit }: { busy: boolean; onSubmit: (code: string) => void }) {
  const [code, setCode] = useState('')
  const input = useFocusOnMount()
  const { t } = useI18n()
  return (
    <AuthForm title={t.signIn.totpTitle} onSubmit={() => onSubmit(code.trim())}>
      <Field label={t.auth.code}>
        <Input
          ref={input}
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
    </AuthForm>
  )
}
