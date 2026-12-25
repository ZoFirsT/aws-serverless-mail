import {
  Body1,
  Button,
  Caption1,
  Link,
  MessageBar,
  MessageBarBody,
  Subtitle2,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { useState } from 'react'
import { errorMessage } from '../api/client'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { AliasOfDialog } from './AliasOfDialog'
import { CatchAllDialog } from './CatchAllDialog'
import { DeleteDomainDialog } from './DeleteDomainDialog'
import { dnsSetup, setupTitle } from './dnsSetup'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { domainStatusLabel, typeLabel } from './labels'
import { useUpdateDomain } from './queries'
import { formatAdminRoute } from './routes'
import type { DomainDetail } from './types'
import { useI18n } from '../i18n/useI18n'
import { DANGER_TONE } from '../design/componentStyles'
import { StatusIndicator } from '../ui/StatusIndicator'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  // Cards side by side where they fit, each as tall as its row.
  sections: { display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(min(360px, 100%), 1fr))', gap: tokens.spacingVerticalL },
  // What destroys stands alone under the rest.
  danger: {
    gridColumn: '1 / -1',
    borderTopColor: tokens.colorStatusDangerForeground1,
    borderRightColor: tokens.colorStatusDangerForeground1,
    borderBottomColor: tokens.colorStatusDangerForeground1,
    borderLeftColor: tokens.colorStatusDangerForeground1,
  },
  row: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM, flexWrap: 'wrap' },
})

interface DomainOverviewProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

export function DomainOverview({ detail, isSuperAdmin }: DomainOverviewProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const { domain } = detail
  const [editingCatchAll, setEditingCatchAll] = useState(false)
  const [editingAlias, setEditingAlias] = useState(false)
  const [deleting, setDeleting] = useState(false)
  // Only super admins may change a suspended domain.
  const canEdit = isSuperAdmin || domain.status !== 'SUSPENDED'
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
      {isSuperAdmin && (
        <section className={ui.section} aria-labelledby="domain-alias">
          <Subtitle2 as="h2" id="domain-alias">
            {t.admin.aliasSection}
          </Subtitle2>
          <Caption1 className={ui.muted}>{t.admin.aliasExplain}</Caption1>
          <div className={styles.row}>
            <Body1>{domain.aliasOf ? t.admin.aliasOf(domain.aliasOf) : t.admin.ownDomain}</Body1>
            <Button onClick={() => setEditingAlias(true)}>
              {t.admin.changeAlias}
            </Button>
          </div>
        </section>
      )}
      {/* An alias domain's mail goes to its target's addresses: it has no catch-all of its own. */}
      {!domain.aliasOf && (
        <section className={ui.section} aria-labelledby="domain-catch-all">
          <Subtitle2 as="h2" id="domain-catch-all">
            {t.admin.catchAll}
          </Subtitle2>
          <Caption1 className={ui.muted}>{t.admin.catchAllExplain}</Caption1>
          <div className={styles.row}>
            <Body1>{domain.catchAll ?? <span className={ui.muted}>{t.admin.none}</span>}</Body1>
            <Button disabled={!canEdit} onClick={() => setEditingCatchAll(true)}>
              {t.admin.changeCatchAll}
            </Button>
          </div>
        </section>
      )}
      {isSuperAdmin && (
        <section className={mergeClasses(ui.section, styles.danger)} aria-labelledby="domain-delete">
          <Subtitle2 as="h2" id="domain-delete">
            {t.admin.deleteDomain}
          </Subtitle2>
          <Caption1 className={ui.muted}>{t.admin.deleteDomainExplain}</Caption1>
          <Button data-tone={DANGER_TONE} onClick={() => setDeleting(true)}>
            {t.admin.deleteDomain}
          </Button>
        </section>
      )}
      {editingCatchAll && <CatchAllDialog domain={domain} onClose={() => setEditingCatchAll(false)} />}
      {editingAlias && <AliasOfDialog domain={domain} onClose={() => setEditingAlias(false)} />}
      {deleting && <DeleteDomainDialog name={domain.name} onClose={() => setDeleting(false)} />}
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

/** Suspend an active domain, lift a suspension, or activate a domain SES has verified. */
function StatusActions({ detail }: { readonly detail: DomainDetail }) {
  const ui = useUiStyles()
  const { t } = useI18n()
  const styles = useStyles()
  const { name, status } = detail.domain
  const update = useUpdateDomain(name)
  const [confirming, setConfirming] = useState(false)

  return (
    <>
      <div className={styles.row}>
        {status === 'ACTIVE' && (
          <Button onClick={() => setConfirming(true)} disabled={update.isPending}>
            {t.admin.suspend}
          </Button>
        )}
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
      <ConfirmDialog
        open={confirming}
        title={t.admin.suspendDomainTitle(name)}
        confirmLabel={t.admin.suspend}
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          update.mutate({ status: 'SUSPENDED' })
        }}
      >
        {t.admin.suspendDomainBody}
      </ConfirmDialog>
    </>
  )
}
