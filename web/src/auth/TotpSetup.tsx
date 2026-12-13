import { Body1, Button, Caption1, Field, Input, Spinner, makeStyles, tokens } from '@fluentui/react-components'
import { type FormEvent, useEffect, useRef, useState } from 'react'
import { formatSecret, qrDataUrl } from './totp'
import type { TotpSetupInfo } from './types'

const QR_SIZE = 180
const WHITESPACE = /\s/g

const useStyles = makeStyles({
  form: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalM },
  qr: { width: `${QR_SIZE}px`, height: `${QR_SIZE}px`, alignSelf: 'center', imageRendering: 'pixelated' },
  qrSpace: { width: `${QR_SIZE}px`, height: `${QR_SIZE}px`, alignSelf: 'center', display: 'grid', placeItems: 'center' },
  secret: { fontFamily: tokens.fontFamilyMonospace, letterSpacing: '0.05em', wordBreak: 'break-all', userSelect: 'all' },
})

/** The drawing belongs to one link, so a new secret never shows an old code. */
type QrState = { readonly uri: string; readonly url?: string; readonly failed?: boolean }

interface TotpSetupProps {
  readonly setup: TotpSetupInfo
  readonly busy: boolean
  readonly onVerify: (code: string) => void
}

/** Shows the QR code and secret for an authenticator app, then asks for its first code. */
export function TotpSetup({ setup, busy, onVerify }: TotpSetupProps) {
  const styles = useStyles()
  const [qr, setQr] = useState<QrState>()
  const [code, setCode] = useState('')
  const codeInput = useRef<HTMLInputElement>(null)

  useEffect(() => {
    let current = true
    qrDataUrl(setup.uri).then(
      (url) => {
        if (current) {
          setQr({ uri: setup.uri, url })
        }
      },
      () => {
        if (current) {
          setQr({ uri: setup.uri, failed: true })
        }
      },
    )
    return () => {
      current = false
    }
  }, [setup.uri])

  // The button that opened this view is gone, so move focus to the next thing to do.
  useEffect(() => codeInput.current?.focus(), [])

  const drawing = qr?.uri === setup.uri ? qr : undefined

  function submit(event: FormEvent): void {
    event.preventDefault()
    onVerify(code.replace(WHITESPACE, ''))
  }

  return (
    <form className={styles.form} onSubmit={submit} aria-label="Set up two-step verification">
      <Body1>
        Scan this code with an authenticator app, such as Google Authenticator, Microsoft Authenticator or 1Password.
      </Body1>
      {drawing?.url && <img className={styles.qr} src={drawing.url} alt="QR code for your authenticator app" />}
      {drawing?.failed && <Body1>The QR code could not be drawn. Enter the key below instead.</Body1>}
      {!drawing && (
        <div className={styles.qrSpace}>
          <Spinner size="small" label="Drawing QR code" />
        </div>
      )}
      <Caption1>Cannot scan? Enter this key in the app instead:</Caption1>
      <code className={styles.secret}>{formatSecret(setup.secret)}</code>
      <Field label="Code from your authenticator app">
        <Input
          ref={codeInput}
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
