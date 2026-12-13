import { Body1, Button, Caption1, Field, Input, Spinner, makeStyles, tokens } from '@fluentui/react-components'
import { type FormEvent, useEffect, useState } from 'react'
import { formatSecret, qrDataUrl } from './totp'
import type { TotpSetupInfo } from './types'

const QR_SIZE = 180

const useStyles = makeStyles({
  form: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalM },
  qr: { width: `${QR_SIZE}px`, height: `${QR_SIZE}px`, alignSelf: 'center', imageRendering: 'pixelated' },
  qrSpace: { width: `${QR_SIZE}px`, height: `${QR_SIZE}px`, alignSelf: 'center', display: 'grid', placeItems: 'center' },
  secret: { fontFamily: tokens.fontFamilyMonospace, letterSpacing: '0.05em', wordBreak: 'break-all', userSelect: 'all' },
})

interface TotpSetupProps {
  readonly setup: TotpSetupInfo
  readonly busy: boolean
  readonly onVerify: (code: string) => void
}

/** Shows the QR code and secret for an authenticator app, then asks for its first code. */
export function TotpSetup({ setup, busy, onVerify }: TotpSetupProps) {
  const styles = useStyles()
  const [qr, setQr] = useState<string>()
  const [code, setCode] = useState('')

  useEffect(() => {
    let current = true
    qrDataUrl(setup.uri).then(
      (url) => current && setQr(url),
      // Without a QR code the secret below still works.
      () => current && setQr(undefined),
    )
    return () => {
      current = false
    }
  }, [setup.uri])

  function submit(event: FormEvent): void {
    event.preventDefault()
    onVerify(code.trim())
  }

  return (
    <form className={styles.form} onSubmit={submit} aria-label="Set up two-step verification">
      <Body1>
        Scan this code with an authenticator app, such as Google Authenticator, Microsoft Authenticator or 1Password.
      </Body1>
      {qr ? (
        <img className={styles.qr} src={qr} alt="QR code for your authenticator app" />
      ) : (
        <div className={styles.qrSpace}>
          <Spinner size="small" label="Drawing QR code" />
        </div>
      )}
      <Caption1>Cannot scan? Enter this key in the app instead:</Caption1>
      <code className={styles.secret}>{formatSecret(setup.secret)}</code>
      <Field label="Code from your authenticator app">
        <Input
          autoComplete="one-time-code"
          inputMode="numeric"
          maxLength={8}
          required
          value={code}
          onChange={(_, d) => setCode(d.value)}
        />
      </Field>
      <Button appearance="primary" type="submit" disabled={busy}>
        Turn on
      </Button>
    </form>
  )
}
