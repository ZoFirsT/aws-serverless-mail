import {
  Body1,
  Button,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { CheckmarkCircle20Filled, ShieldError20Regular } from '@fluentui/react-icons'
import { useEffect, useRef, useState } from 'react'
import { describeSetupError } from '../auth/errors'
import { TotpSetup } from '../auth/TotpSetup'
import type { AuthService, TotpSetupInfo } from '../auth/types'
import { useSetTotpEnabled, useTotpEnabled } from '../shell/useTotpEnabled'
import { useI18n } from '../i18n/useI18n'
import { SettingsCard } from './SettingsCard'

const useStyles = makeStyles({
  // Whether it is on, in a tile of the state's own tint.
  status: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalS,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalM}`,
    borderRadius: tokens.borderRadiusLarge,
    fontWeight: tokens.fontWeightSemibold,
  },
  // A button as wide as its words, not as wide as the card.
  action: { justifySelf: 'start' },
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

interface TwoStepCardProps {
  readonly auth: AuthService
  readonly email: string
}

/** Two-step verification: whether it is on, and setting it up. */
export function TwoStepCard({ auth, email }: TwoStepCardProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const mfa = useTotpEnabled(auth)
  const setTotpEnabled = useSetTotpEnabled()
  const [progress, setProgress] = useState<Progress>(NOT_STARTED)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  // Bumped on leaving, so a request that finishes later cannot bring the old key back.
  const visit = useRef(0)
  useEffect(
    () => () => {
      visit.current += 1
    },
    [],
  )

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
    <SettingsCard title={t.security.twoStep}>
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
            <Button className={styles.action} appearance="primary" disabled={busy} onClick={() => void run(finish)}>
              {t.security.finish}
            </Button>
          )}
          {!progress.verified && progress.setup && (
            <TotpSetup setup={progress.setup} busy={busy} onVerify={(code) => void verify(code)} />
          )}
          {!progress.setup && (
            <>
              <Body1>{t.security.explain}</Body1>
              <Button className={styles.action} appearance="primary" disabled={busy} onClick={() => void start()}>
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
    </SettingsCard>
  )
}
