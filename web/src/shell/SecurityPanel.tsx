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
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { CheckmarkCircle20Filled, Dismiss24Regular, ShieldError20Regular } from '@fluentui/react-icons'
import { useRef, useState } from 'react'
import { describeSetupError } from '../auth/errors'
import { TotpSetup } from '../auth/TotpSetup'
import type { AuthService, TotpSetupInfo } from '../auth/types'
import { useSetTotpEnabled, useTotpEnabled } from './useTotpEnabled'
import { useI18n } from '../i18n/useI18n'
import { ReturnFocus } from '../ui/ReturnFocus'
import { ACCOUNT_BUTTON_ID } from './accountMenu'

const useStyles = makeStyles({
  body: { display: 'flex', flexDirection: 'column', gap: tokens.spacingVerticalM },
  // Whether it is on, in a tile of the state's own tint.
  status: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalS,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalM}`,
    borderRadius: tokens.borderRadiusLarge,
    fontWeight: tokens.fontWeightSemibold,
  },
  on: { color: tokens.colorStatusSuccessForeground1, backgroundColor: tokens.colorStatusSuccessBackground1 },
  off: { color: tokens.colorStatusWarningForeground1, backgroundColor: tokens.colorStatusWarningBackground1 },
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
  const { t } = useI18n()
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
        setError(describeSetupError(e, t.auth))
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
      <ReturnFocus fallbackId={ACCOUNT_BUTTON_ID} />
      <DrawerHeader>
        <DrawerHeaderTitle action={<Button appearance="subtle" aria-label={t.common.close} icon={<Dismiss24Regular />} onClick={close} />}>
          {t.security.title}
        </DrawerHeaderTitle>
      </DrawerHeader>
      <DrawerBody className={styles.body}>
        <Subtitle2 as="h2">{t.security.twoStep}</Subtitle2>
        {mfa.isPending && <Spinner size="small" label={t.security.checking} />}
        {mfa.isError && (
          <MessageBar intent="error">
            <MessageBarBody>{t.security.checkFailed}</MessageBarBody>
            <MessageBarActions>
              <Button size="small" onClick={() => void mfa.refetch()}>
                {t.common.retry}
              </Button>
            </MessageBarActions>
          </MessageBar>
        )}
        <div role="status">
          {mfa.data === true && (
            <Body1 className={mergeClasses(styles.status, styles.on)}>
              <CheckmarkCircle20Filled aria-hidden />
              {t.security.on}
            </Body1>
          )}
        </div>
        {mfa.data === false && (
          <>
            <Body1 className={mergeClasses(styles.status, styles.off)}>
              <ShieldError20Regular aria-hidden />
              {t.security.off}
            </Body1>
            {progress.verified && (
              <Button appearance="primary" disabled={busy} onClick={() => void run(finish)}>
                {t.security.finish}
              </Button>
            )}
            {!progress.verified && progress.setup && (
              <TotpSetup setup={progress.setup} busy={busy} onVerify={(code) => void verify(code)} />
            )}
            {!progress.setup && (
              <>
                <Body1>{t.security.explain}</Body1>
                <Button appearance="primary" disabled={busy} onClick={() => void start()}>
                  {t.security.setUp}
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
