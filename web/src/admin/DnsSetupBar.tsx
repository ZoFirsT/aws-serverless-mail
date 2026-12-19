import { Button, MessageBar, MessageBarActions, MessageBarBody, MessageBarTitle, type MessageBarProps } from '@fluentui/react-components'
import { useEffect, useState } from 'react'
import { useI18n } from '../i18n/useI18n'
import { dnsSetup, setupTitle, type SetupPhase } from './dnsSetup'
import { formatAuditTime } from './format'
import { adminErrorMessage } from './labels'
import { useCheckDomain, useUpdateDomain } from './queries'
import type { DomainDetail } from './types'

/** The API does not look again within this time of a check (CheckCooldown in backend/internal/onboarding). */
const CHECK_COOLDOWN_MS = 30_000

const INTENTS: Readonly<Record<SetupPhase, MessageBarProps['intent']>> = {
  publish: 'info',
  failed: 'error',
  unchecked: 'info',
  repair: 'warning',
  move: 'warning',
  done: 'success',
}

interface DnsSetupBarProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

/** How far the domain is, what comes next, and a way to look now instead of at the next round. */
export function DnsSetupBar({ detail, isSuperAdmin }: DnsSetupBarProps) {
  const { t, locale } = useI18n()
  const { name } = detail.domain
  const check = useCheckDomain(name)
  const update = useUpdateDomain(name)
  const [isFresh, setFresh] = useCooldown()
  const setup = dnsSetup(detail)
  if (!setup) {
    return null
  }
  const words = t.admin.dns.setup
  const { phase, checkedAt } = setup
  const body = phase === 'failed' && !isSuperAdmin ? words.failedAsk : words.bodies[phase]
  const error = phase === 'failed' ? update.error : check.error
  const restLabel = isFresh && !check.isError ? words.justChecked : words.checkNow
  const checkLabel = check.isPending ? words.checking : restLabel
  return (
    <>
      <MessageBar intent={INTENTS[phase]} layout="multiline">
        <MessageBarBody>
          {/* Not the time of the last check: a screen reader would say it every few minutes. */}
          <span role="status">
            <MessageBarTitle>{setupTitle(setup, t.admin.dns)}</MessageBarTitle> {body}
          </span>
          {checkedAt !== undefined && ` ${words.lastChecked(formatAuditTime(checkedAt, locale))}`}
        </MessageBarBody>
        <MessageBarActions>
          {phase === 'failed' ? (
            isSuperAdmin && (
              <Button onClick={() => update.mutate({ status: 'VERIFYING' })} disabledFocusable={update.isPending}>
                {t.admin.checkAgain}
              </Button>
            )
          ) : (
            <Button onClick={() => check.mutate(undefined, { onSettled: setFresh })} disabledFocusable={check.isPending || isFresh}>
              {checkLabel}
            </Button>
          )}
        </MessageBarActions>
      </MessageBar>
      {error && (
        <MessageBar intent="error">
          <MessageBarBody role="alert">{adminErrorMessage(error, t.admin)}</MessageBarBody>
        </MessageBar>
      )}
    </>
  )
}

/** Whether the last check is still fresh, and a way to say it just happened. */
function useCooldown(): readonly [boolean, () => void] {
  const [isFresh, setIsFresh] = useState(false)
  useEffect(() => {
    if (!isFresh) {
      return undefined
    }
    const timer = setTimeout(() => setIsFresh(false), CHECK_COOLDOWN_MS)
    return () => clearTimeout(timer)
  }, [isFresh])
  return [isFresh, () => setIsFresh(true)]
}
