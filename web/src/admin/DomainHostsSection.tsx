import { Body1, Caption1, Link, Subtitle2, makeStyles, tokens } from '@fluentui/react-components'
import { useId } from 'react'
import { useI18n } from '../i18n/useI18n'
import { DnsTable, type DnsTableProps } from './DnsTable'
import { hostsSetup, hostsStatusLabel, type PublishPolicies } from './domainHosts'
import { formatAuditTime } from './format'
import type { DomainDetail } from './types'
import { StatusIndicator } from '../ui/StatusIndicator'

const useStyles = makeStyles({
  section: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM },
  step: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalS },
  status: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, flexWrap: 'wrap' },
  hint: { color: tokens.colorNeutralForeground3 },
})

interface DomainHostsSectionProps extends Pick<DnsTableProps, 'copied' | 'copy'> {
  readonly detail: DomainDetail
}

/**
 * The records a domain can do without: its own address of the webmail, then
 * those that make other servers deliver over TLS only, which must come after.
 */
export function DomainHostsSection({ detail, copied, copy }: DomainHostsSectionProps) {
  const { t, locale } = useI18n()
  const styles = useStyles()
  const titleId = useId()
  const { hosts } = detail
  const setup = hostsSetup(detail)
  if (!hosts || !setup) {
    return null
  }
  const words = t.admin.hosts
  const when: Readonly<Record<PublishPolicies, string>> = {
    now: '',
    later: words.policiesLater,
    needMx: words.policiesNeedMx,
    remove: words.policiesRemove,
  }
  const status = hostsStatusLabel(hosts.status, words)
  const { webmail } = setup
  return (
    <section className={styles.section} aria-labelledby={titleId}>
      <Subtitle2 as="h2" id={titleId}>
        {words.title}
      </Subtitle2>
      <Caption1 className={styles.hint}>{words.explain}</Caption1>
      <div role="status" className={styles.status}>
        <StatusIndicator color={status.color}>
          {status.text}
        </StatusIndicator>
        <Body1>
          {status.body} {hosts.retryAt && words.retry(formatAuditTime(hosts.retryAt, locale))}
        </Body1>
        {webmail && (
          <Link href={`https://${webmail}/`} target="_blank" rel="noopener noreferrer">
            {words.open(webmail)}
          </Link>
        )}
      </div>
      <div className={styles.step}>
        <Subtitle2 as="h3">{words.addresses}</Subtitle2>
        <Caption1 className={styles.hint}>{words.addressesHint}</Caption1>
        <DnsTable label={words.addresses} records={setup.addresses} copied={copied} copy={copy} />
      </div>
      <div className={styles.step}>
        <Subtitle2 as="h3">{words.policies}</Subtitle2>
        <Caption1 className={styles.hint}>
          {words.policiesHint} {when[setup.publishPolicies]}
        </Caption1>
        <DnsTable label={words.policies} records={setup.policies} copied={copied} copy={copy} />
        <Caption1 className={styles.hint}>{words.leaving}</Caption1>
      </div>
    </section>
  )
}
