import { Body1, Button, Caption1, Link, MessageBar, MessageBarBody, Subtitle2, makeStyles, tokens } from '@fluentui/react-components'
import { errorMessage } from '../api/client'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { DomainShortcuts } from './DomainShortcuts'
import { dnsSetup, setupTitle } from './dnsSetup'
import { domainStatusLabel, typeLabel } from './labels'
import { useUpdateDomain } from './queries'
import { formatAdminRoute } from './routes'
import type { DomainDetail } from './types'
import { useI18n } from '../i18n/useI18n'
import { StatusIndicator } from '../ui/StatusIndicator'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  sections: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL, maxWidth: '880px' },
  row: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM, flexWrap: 'wrap' },
})

interface DomainOverviewProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

/** Where the domain stands, what it waits for, and the way to its everyday places. */
export function DomainOverview({ detail, isSuperAdmin }: DomainOverviewProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const { domain } = detail
  const status = domainStatusLabel(domain, t.admin)

  return (
    <div className={styles.sections}>
      <section className={ui.section} aria-labelledby="domain-status">
        <Subtitle2 as="h2" id="domain-status">
          {t.admin.status}
        </Subtitle2>
        <Body1 className={styles.row}>
          <StatusIndicator color={status.color}>{status.text}</StatusIndicator>
          <span className={ui.muted}>{typeLabel(domain, t.admin)}</span>
        </Body1>
        <SetupStep detail={detail} />
        {domain.sendingPaused && <SendingPaused name={domain.name} isSuperAdmin={isSuperAdmin} />}
        {isSuperAdmin && <StatusActions detail={detail} />}
      </section>
      <DomainShortcuts domain={domain} />
    </div>
  )
}

/** What is left to do before the domain's mail is here, with the way to its DNS records. */
function SetupStep({ detail }: { readonly detail: DomainDetail }) {
  const { t } = useI18n()
  const setup = dnsSetup(detail)
  if (!setup || setup.phase === 'done' || setup.phase === 'unchecked') {
    return null
  }
  const href = formatAdminRoute({ domain: detail.domain.name, tab: 'dns' })
  return (
    <Body1>
      {setupTitle(setup, t.admin.dns)} ·{' '}
      <Link href={href} onClick={(event) => handleInAppClick(event, () => navigateTo(href))}>
        {t.admin.dns.setup.seeRecords}
      </Link>
    </Body1>
  )
}

/** The platform paused the domain's sending; a super admin resumes it once the cause is found. */
function SendingPaused({ name, isSuperAdmin }: { readonly name: string; readonly isSuperAdmin: boolean }) {
  const { t } = useI18n()
  const update = useUpdateDomain(name)
  return (
    <>
      <MessageBar intent="warning" layout="multiline">
        <MessageBarBody>{t.admin.sendingPaused.explain}</MessageBarBody>
      </MessageBar>
      {isSuperAdmin && (
        <Button onClick={() => update.mutate({ sendingPaused: false })} disabled={update.isPending}>
          {t.admin.sendingPaused.resume}
        </Button>
      )}
      {update.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(update.error, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </>
  )
}

/** Lift a suspension, or activate a domain SES has verified. */
function StatusActions({ detail }: { readonly detail: DomainDetail }) {
  const ui = useUiStyles()
  const { t } = useI18n()
  const styles = useStyles()
  const { name, status } = detail.domain
  const update = useUpdateDomain(name)

  if (status === 'ACTIVE') {
    return null
  }
  return (
    <>
      <div className={styles.row}>
        {status === 'SUSPENDED' && (
          <Button onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
            {t.admin.liftSuspension}
          </Button>
        )}
        {status === 'FAILED' && (
          <>
            <Button appearance="primary" onClick={() => update.mutate({ status: 'VERIFYING' })} disabled={update.isPending}>
              {t.admin.checkAgain}
            </Button>
            <Button onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
              {t.admin.activate}
            </Button>
            <Caption1 className={ui.muted}>{t.admin.checkAgainHint}</Caption1>
          </>
        )}
        {(status === 'PENDING_DNS' || status === 'VERIFYING') && (
          <>
            <Button appearance="primary" onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
              {t.admin.activate}
            </Button>
            <Caption1 className={ui.muted}>{t.admin.activateHint}</Caption1>
          </>
        )}
      </div>
      {update.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(update.error, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </>
  )
}
