import {
  Body1,
  Button,
  DrawerBody,
  DrawerHeader,
  DrawerHeaderTitle,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  OverlayDrawer,
  Spinner,
  Subtitle2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { CheckmarkCircle20Filled, Dismiss24Regular, ShieldError20Regular } from '@fluentui/react-icons'
import { useRef, useState } from 'react'
import { describeSetupError } from '../auth/errors'
import { TotpSetup } from '../auth/TotpSetup'
import type { AuthService, TotpSetupInfo } from '../auth/types'
import { useSetTotpEnabled, useTotpEnabled } from './useTotpEnabled'

const useStyles = makeStyles({
  body: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalM },
  status: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS },
  on: { color: tokens.colorPaletteGreenForeground1 },
  off: { color: tokens.colorPaletteRedForeground1 },
})

/** Setup got as far as a checked code; only making TOTP the preferred method is left. */
type Progress = { readonly setup?: TotpSetupInfo; readonly verified: boolean }
const NOT_STARTED: Progress = { verified: false }

function totpNotOn(): Error {
  const error = new Error('Cognito does not report TOTP as enabled')
  error.name = 'TotpNotOnError'
  return error
}

interface SecurityPanelProps {
  readonly auth: AuthService
  readonly email: string
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel, like a console's settings blade, for two-step verification. */
export function SecurityPanel({ auth, email, open, onClose }: SecurityPanelProps) {
  const styles = useStyles()
  const mfa = useTotpEnabled(auth, open)
  const setTotpEnabled = useSetTotpEnabled()
  const [progress, setProgress] = useState<Progress>(NOT_STARTED)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  // Bumped on close, so a request that finishes later cannot bring the old key back.
  const visit = useRef(0)

  function close(): void {
    visit.current += 1
    setProgress(NOT_STARTED)
    setError(undefined)
    setBusy(false)
    onClose()
  }

  async function run(action: (isCurrent: () => boolean) => Promise<void>): Promise<void> {
    const thisVisit = visit.current
    const isCurrent = () => visit.current === thisVisit
    setBusy(true)
    setError(undefined)
    try {
      await action(isCurrent)
    } catch (e) {
      if (isCurrent()) {
        setError(describeSetupError(e))
      }
    } finally {
      if (isCurrent()) {
        setBusy(false)
      }
    }
  }

  /** Makes TOTP preferred, then believes only Cognito that it is on. */
  async function finish(isCurrent: () => boolean): Promise<void> {
    await auth.preferTotp()
    if (!(await auth.isTotpEnabled())) {
      throw totpNotOn()
    }
    if (isCurrent()) {
      setTotpEnabled(true)
      setProgress(NOT_STARTED)
    }
  }

  const start = () =>
    run(async (isCurrent) => {
      const setup = await auth.startTotpSetup(email)
      if (isCurrent()) {
        setProgress({ setup, verified: false })
      }
    })

  const verify = (code: string) =>
    run(async (isCurrent) => {
      await auth.verifyTotpSetup(code)
      if (isCurrent()) {
        setProgress((p) => ({ ...p, verified: true }))
      }
      await finish(isCurrent)
    })

  return (
    <OverlayDrawer position="end" size="medium" open={open} onOpenChange={(_, data) => !data.open && close()}>
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label="Close" icon={<Dismiss24Regular />} onClick={close} />}>
          Security
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Subtitle2 as="h2">Two-step verification</Subtitle2>
        {mfa.isPending && <Spinner size="small" label="Checking" />}
        {mfa.isError && (
          <MessageBar intent="error">
            <MessageBarBody>Could not check two-step verification.</MessageBarBody>
            <MessageBarActions>
              <Button size="small" onClick={() => void mfa.refetch()}>
                Retry
              </Button>
            </MessageBarActions>
          </MessageBar>
        )}
        <div role="status">
          {mfa.data === true && (
            <Body1 className={styles.status}>
              <CheckmarkCircle20Filled className={styles.on} aria-hidden />
              Two-step verification is on.
            </Body1>
          )}
        </div>
        {mfa.data === false && (
          <>
            <Body1 className={styles.status}>
              <ShieldError20Regular className={styles.off} aria-hidden />
              Two-step verification is off.
            </Body1>
            {progress.verified && (
              <Button appearance="primary" disabled={busy} onClick={() => void run(finish)}>
                Finish turning on
              </Button>
            )}
            {!progress.verified && progress.setup && (
              <TotpSetup setup={progress.setup} busy={busy} onVerify={(code) => void verify(code)} />
            )}
            {!progress.setup && (
              <>
                <Body1>After you turn it on, signing in asks for a code from an authenticator app as well as your password.</Body1>
                <Button appearance="primary" disabled={busy} onClick={() => void start()}>
                  Set up
                </Button>
              </>
            )}
          </>
        )}
        <div role="alert">
          {error && (
            <MessageBar intent="error">
              <MessageBarBody>{error}</MessageBarBody>
            </MessageBar>
          )}
        </div>
      </DrawerBody>
    </OverlayDrawer>
  )
}
