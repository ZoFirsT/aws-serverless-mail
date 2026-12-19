import { Button, Field, Input, Link, Text } from '@fluentui/react-components'
import { useState } from 'react'
import { useI18n } from '../i18n/useI18n'
import { CODE_INPUT_LENGTH, readCode } from '../ui/oneTimeCode'
import { AuthForm } from './AuthForm'
import { useFocusOnMount } from './useFocusOnMount'

interface ForgotFormProps {
  readonly busy: boolean
  readonly initialEmail: string
  readonly onSubmit: (email: string) => void
  readonly onBack: (email: string) => void
}

/** Asks for a code to the recovery address of an account. */
export function ForgotForm({ busy, initialEmail, onSubmit, onBack }: ForgotFormProps) {
  const { t } = useI18n()
  const [email, setEmail] = useState(initialEmail)
  const input = useFocusOnMount()
  return (
    <AuthForm title={t.signIn.forgotTitle} onSubmit={() => !busy && onSubmit(email.trim().toLowerCase())}>
      <Text>{t.signIn.forgotHint}</Text>
      <Field label={t.signIn.email}>
        <Input ref={input} type="email" autoComplete="username" required value={email} onChange={(_, d) => setEmail(d.value)} />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        {t.signIn.sendCode}
      </Button>
      <Text>{t.signIn.forgotHelp}</Text>
      <BackLink busy={busy} onBack={() => onBack(email)} />
    </AuthForm>
  )
}

/** For a platform without password recovery: only an admin can reset the password. */
export function AskAdmin({ onBack }: { readonly onBack: () => void }) {
  const { t } = useI18n()
  return (
    <AuthForm title={t.signIn.forgotTitle} onSubmit={onBack}>
      <Text>{t.signIn.askAdmin}</Text>
      <BackLink busy={false} onBack={onBack} />
    </AuthForm>
  )
}

interface CodeFormProps {
  readonly busy: boolean
  readonly email: string
  readonly onSubmit: (code: string) => Promise<void>
  /** Says whether the request went through. */
  readonly onNewCode: () => Promise<boolean>
  readonly onBack: () => void
}

/** Takes the code from the recovery address. Nothing here says whether the account exists. */
export function RecoveryCodeForm({ busy, email, onSubmit, onNewCode, onBack }: CodeFormProps) {
  const { t } = useI18n()
  const [typed, setTyped] = useState('')
  const [sentAgain, setSentAgain] = useState(false)
  const input = useFocusOnMount()
  const code = readCode(typed)
  const problem = typed !== '' && code === undefined ? t.signIn.codeShape : undefined

  async function newCode(): Promise<void> {
    setSentAgain(false)
    if (await onNewCode()) {
      setTyped('')
      setSentAgain(true)
    }
  }

  return (
    <AuthForm title={t.signIn.codeTitle} onSubmit={() => !busy && code && void onSubmit(code)}>
      <Text>{t.signIn.codeHint(email)}</Text>
      <Field label={t.signIn.mailedCode} validationState={problem ? 'error' : 'none'} validationMessage={problem}>
        <Input
          ref={input}
          autoComplete="one-time-code"
          autoCapitalize="characters"
          spellCheck={false}
          maxLength={CODE_INPUT_LENGTH}
          value={typed}
          onChange={(_, d) => {
            setTyped(d.value)
            setSentAgain(false)
          }}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy || code === undefined}>
        {t.signIn.useCode}
      </Button>
      <Button disabled={busy} onClick={() => void newCode()}>
        {t.signIn.newCode}
      </Button>
      <div role="status">{sentAgain && <Text>{t.signIn.newCodeSent}</Text>}</div>
      <Text>{t.signIn.forgotHelp}</Text>
      <BackLink busy={busy} onBack={onBack} />
    </AuthForm>
  )
}

/** Waits for a request on its way: its answer moves the page on. */
function BackLink({ busy, onBack }: { readonly busy: boolean; readonly onBack: () => void }) {
  const { t } = useI18n()
  return (
    <Link as="button" type="button" disabled={busy} onClick={onBack}>
      {t.signIn.backToSignIn}
    </Link>
  )
}
