import {
  Body1,
  Button,
  DrawerBody,
  DrawerHeader,
  DrawerHeaderTitle,
  MessageBar,
  MessageBarBody,
  OverlayDrawer,
  Spinner,
  Subtitle2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { CheckmarkCircle20Filled, Dismiss24Regular, ShieldError20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { describeAuthError } from '../auth/errors'
import { TotpSetup } from '../auth/TotpSetup'
import type { AuthService, TotpSetupInfo } from '../auth/types'
import { useRefreshTotpEnabled, useTotpEnabled } from './useTotpEnabled'

const useStyles = makeStyles({
  body: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalM },
  status: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS },
  on: { color: tokens.colorPaletteGreenForeground1 },
  off: { color: tokens.colorPaletteRedForeground1 },
})

interface SecurityPanelProps {
  readonly auth: AuthService
  readonly email: string
  readonly open: boolean
  readonly onClose: () => void
}

/** A side panel, like a console's settings blade, for two-step verification. */
export function SecurityPanel({ auth, email, open, onClose }: SecurityPanelProps) {
  const styles = useStyles()
  const mfa = useTotpEnabled(auth)
  const refreshMfa = useRefreshTotpEnabled()
  const [setup, setSetup] = useState<TotpSetupInfo>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()

  async function run(action: () => Promise<void>): Promise<void> {
    setBusy(true)
    setError(undefined)
    try {
      await action()
    } catch (e) {
      setError(describeAuthError(e))
    } finally {
      setBusy(false)
    }
  }

  const start = () => run(async () => setSetup(await auth.startTotpSetup(email)))
  const verify = (code: string) =>
    run(async () => {
      await auth.finishTotpSetup(code)
      setSetup(undefined)
      await refreshMfa()
    })

  return (
    <OverlayDrawer position="end" size="medium" open={open} onOpenChange={(_, data) => !data.open && onClose()}>
      <DrawerHeader>
        <DrawerHeaderTitle
          action={<Button appearance="subtle" aria-label="Close" icon={<Dismiss24Regular />} onClick={onClose} />}
        >
          Security
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Subtitle2 as="h2">Two-step verification</Subtitle2>
        {mfa.isPending && <Spinner size="small" label="Checking" />}
        {mfa.isError && <Body1>Could not check two-step verification. Close this panel and try again.</Body1>}
        {mfa.data === true && (
          <Body1 className={styles.status}>
            <CheckmarkCircle20Filled className={styles.on} aria-hidden />
            Two-step verification is on.
          </Body1>
        )}
        {mfa.data === false && (
          <>
            <Body1 className={styles.status}>
              <ShieldError20Regular className={styles.off} aria-hidden />
              Two-step verification is off.
            </Body1>
            {setup ? (
              <TotpSetup setup={setup} busy={busy} onVerify={(code) => void verify(code)} />
            ) : (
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
