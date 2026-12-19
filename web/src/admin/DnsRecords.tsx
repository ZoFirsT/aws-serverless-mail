import {
  Button,
  Caption1,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Subtitle2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { ArrowDownload20Regular, Checkmark16Regular, Copy20Regular } from '@fluentui/react-icons'
import { errorMessage } from '../api/client'
import { saveTextFile } from '../browser'
import { isInbound } from './dnsSetup'
import { DnsSetupBar } from './DnsSetupBar'
import { DnsTable } from './DnsTable'
import { DomainHostsSection } from './DomainHostsSection'
import { isHostname } from './routes'
import { useProvisionDomain } from './queries'
import type { DomainDetail } from './types'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'
import { useCopy } from '../ui/useCopy'

const BIND_KEY = 'bind'

const useStyles = makeStyles({
  stack: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL },
  // minmax(0, …): the table scrolls in its own box, not the page.
  step: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalS },
  toolbar: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3 },
  srOnly: {
    position: 'absolute',
    width: '1px',
    height: '1px',
    overflow: 'hidden',
    clip: 'rect(0 0 0 0)',
    whiteSpace: 'nowrap',
  },
})

/** The domain names the file when it is a plain host name, as it always should be. */
function zoneFileName(name: string): string {
  return isHostname(name) ? `${name}.zone` : 'dns.zone'
}

interface DnsRecordsProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

/**
 * The records in two steps. The MX record comes last: the platform refuses a
 * domain's mail until the domain is active, so mail moved earlier is lost.
 */
export function DnsRecords({ detail, isSuperAdmin }: DnsRecordsProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const { copied, copyFailed, copy } = useCopy()
  const { domain, dns } = detail
  if (!dns) {
    return <DnsPending name={domain.name} isSuperAdmin={isSuperAdmin} />
  }
  const takesMail = domain.status === 'ACTIVE'
  return (
    <div className={styles.stack}>
      <DnsSetupBar detail={detail} isSuperAdmin={isSuperAdmin} />
      {copyFailed && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.admin.dns.copyFailed}</MessageBarBody>
        </MessageBar>
      )}
      <span role="status" className={styles.srOnly}>
        {copied === undefined ? '' : t.admin.dns.copiedToClipboard}
      </span>
      <section className={styles.step}>
        <Subtitle2 as="h2">{t.admin.dns.steps.verify}</Subtitle2>
        <Caption1 className={styles.hint}>
          {t.admin.dns.publish} {!takesMail && t.admin.dns.keepMx}
        </Caption1>
        <DnsTable label={t.admin.dns.steps.verify} records={dns.records.filter((r) => !isInbound(r))} copied={copied} copy={copy} />
      </section>
      <section className={styles.step}>
        <Subtitle2 as="h2">{t.admin.dns.steps.move}</Subtitle2>
        <Caption1 className={styles.hint}>{moveAdvice(detail, t.admin.dns.steps)}</Caption1>
        <DnsTable label={t.admin.dns.steps.move} records={dns.records.filter(isInbound)} copied={copied} copy={copy} />
      </section>
      <div className={styles.toolbar}>
        <Button icon={copied === BIND_KEY ? <Checkmark16Regular /> : <Copy20Regular />} onClick={() => void copy(BIND_KEY, dns.bind)}>
          {copied === BIND_KEY ? t.admin.dns.copied : t.admin.dns.copyBind}
        </Button>
        <Button icon={<ArrowDownload20Regular />} onClick={() => saveTextFile(zoneFileName(domain.name), dns.bind)}>
          {t.admin.dns.downloadBind}
        </Button>
        {!takesMail && <Caption1 className={styles.hint}>{t.admin.dns.bindWithoutMx}</Caption1>}
      </div>
      <DomainHostsSection detail={detail} copied={copied} copy={copy} />
    </div>
  )
}

/** What to do about the MX record: nothing yet, put it in place, or nothing more. */
function moveAdvice({ domain, dns }: DomainDetail, steps: Messages['admin']['dns']['steps']): string {
  const mailboxes = steps.mailboxes(domain.aliasOf ?? domain.name)
  if (domain.status === 'SUSPENDED') {
    return steps.moveSuspended
  }
  if (domain.status !== 'ACTIVE') {
    return `${steps.moveLater} ${mailboxes}`
  }
  const isHere = dns?.records.filter(isInbound).every((r) => r.state === 'found')
  return isHere ? steps.keepOld : `${mailboxes} ${steps.moveNow} ${steps.keepOld}`
}

function DnsPending({ name, isSuperAdmin }: { readonly name: string; readonly isSuperAdmin: boolean }) {
  const { t } = useI18n()
  const styles = useStyles()
  const provision = useProvisionDomain(name)
  return (
    <div className={styles.stack}>
      <MessageBar intent="info">
        <MessageBarBody>
          {t.admin.dns.pending} {isSuperAdmin ? t.admin.dns.pendingSetUp : t.admin.dns.pendingAsk}
        </MessageBarBody>
        {isSuperAdmin && (
          <MessageBarActions>
            <Button size="small" onClick={() => provision.mutate()} disabled={provision.isPending}>
              {t.admin.dns.setUpIdentity}
            </Button>
          </MessageBarActions>
        )}
      </MessageBar>
      {provision.data?.dnsPending && (
        <MessageBar intent="warning">
          <MessageBarBody>{t.admin.dns.noDkim}</MessageBarBody>
        </MessageBar>
      )}
      {provision.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(provision.error, t.errors)}</MessageBarBody>
        </MessageBar>
      )}
    </div>
  )
}
