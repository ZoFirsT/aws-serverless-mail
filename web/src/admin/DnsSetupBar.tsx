import { Button, MessageBar, MessageBarActions, MessageBarBody, MessageBarTitle, type MessageBarProps } from '@fluentui/react-components'
import { useEffect, useState } from 'react'
import { useI18n } from '../i18n/useI18n'
import { dnsSetup, setupTitle, type SetupPhase } from './dnsSetup'
import { formatAuditTime } from './format'
import { adminErrorMessage } from './labels'
import { useCheckDomain, useUpdateDomain } from './queries'
import type { DomainDetail } from './types'

/** The API takes a check this recent as fresh, and does not look again. */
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
  return (
    <>
      {/* A new step is a new bar, so a screen reader announces it. */}
      <MessageBar key={phase} intent={INTENTS[phase]} layout="multiline">
        <MessageBarBody>
          <MessageBarTitle>{setupTitle(setup, t.admin.dns)}</MessageBarTitle>
          {body}
          {checkedAt !== undefined && ` ${words.lastChecked(formatAuditTime(checkedAt, locale))}`}
        </MessageBarBody>
        <MessageBarActions>
          {phase === 'failed' ? (
            isSuperAdmin && (
              <Button onClick={() => update.mutate({ status: 'VERIFYING' })} disabled={update.isPending}>
                {t.admin.checkAgain}
              </Button>
            )
          ) : (
            <Button onClick={() => check.mutate(undefined, { onSuccess: setFresh })} disabled={check.isPending || isFresh}>
              {check.isPending ? words.checking : words.checkNow}
            </Button>
          )}
        </MessageBarActions>
      </MessageBar>
      {error && (
        <MessageBar intent="error">
          <MessageBarBody>{adminErrorMessage(error, t.admin)}</MessageBarBody>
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
