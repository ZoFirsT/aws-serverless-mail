import { Body1, Button, Caption1, MessageBar, MessageBarBody, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { type ReactNode, useId, useState } from 'react'
import { errorMessage } from '../api/client'
import { DANGER_TONE } from '../design/componentStyles'
import { radius } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useUiStyles } from '../ui/styles'
import { AliasOfDialog } from './AliasOfDialog'
import { CatchAllDialog } from './CatchAllDialog'
import { DeleteDomainDialog } from './DeleteDomainDialog'
import { useUpdateDomain } from './queries'
import type { DomainDetail } from './types'

const useStyles = makeStyles({
  page: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL, maxWidth: '880px' },
  card: {
    backgroundColor: tokens.colorNeutralBackground1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
  },
  // What stops mail or destroys stands apart.
  danger: {
    borderTopColor: tokens.colorStatusDangerForeground1,
    borderRightColor: tokens.colorStatusDangerForeground1,
    borderBottomColor: tokens.colorStatusDangerForeground1,
    borderLeftColor: tokens.colorStatusDangerForeground1,
  },
  // What the setting is and is set to, then the way to change it.
  row: {
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr) auto',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXL,
    padding: tokens.spacingHorizontalXXL,
    ':not(:first-child)': { borderTop: `1px solid ${tokens.colorNeutralStroke2}` },
    [NARROW_MEDIA]: { gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalM, padding: tokens.spacingHorizontalL },
  },
  words: { display: 'grid', gap: tokens.spacingVerticalXXS },
  title: { margin: 0, fontSize: tokens.fontSizeBase400, fontWeight: tokens.fontWeightSemibold, lineHeight: tokens.lineHeightBase500 },
  value: { fontWeight: tokens.fontWeightSemibold, overflowWrap: 'anywhere' },
  action: { justifySelf: 'start' },
  error: { gridColumn: '1 / -1' },
})

interface SettingRowProps {
  readonly title: string
  readonly description: string
  readonly value?: ReactNode
  readonly action: ReactNode
  readonly children?: ReactNode
}

function SettingRow({ title, description, value, action, children }: SettingRowProps) {
  const styles = useStyles()
  const ui = useUiStyles()
  const headingId = useId()
  return (
    <section className={styles.row} aria-labelledby={headingId}>
      <div className={styles.words}>
        <h2 id={headingId} className={styles.title}>
          {title}
        </h2>
        <Caption1 className={ui.muted}>{description}</Caption1>
        {value !== undefined && <Body1 className={styles.value}>{value}</Body1>}
      </div>
      <div className={styles.action}>{action}</div>
      {children}
    </section>
  )
}

interface DomainSettingsProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

/** How one domain behaves: where unknown addresses go, what it is an alias of, and how to stop or remove it. */
export function DomainSettings({ detail, isSuperAdmin }: DomainSettingsProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const { domain } = detail
  const [editingCatchAll, setEditingCatchAll] = useState(false)
  const [editingAlias, setEditingAlias] = useState(false)
  const [deleting, setDeleting] = useState(false)
  // Only super admins may change a suspended domain.
  const canEdit = isSuperAdmin || domain.status !== 'SUSPENDED'

  return (
    <div className={styles.page}>
      {(isSuperAdmin || !domain.aliasOf) && (
        <div className={styles.card}>
          {/* An alias domain's mail goes to its target's addresses: it has no catch-all of its own. */}
          {!domain.aliasOf && (
            <SettingRow
              title={t.admin.catchAll}
              description={t.admin.catchAllExplain}
              value={domain.catchAll ?? <span className={ui.muted}>{t.admin.none}</span>}
              action={
                <Button disabled={!canEdit} onClick={() => setEditingCatchAll(true)}>
                  {t.admin.changeCatchAll}
                </Button>
              }
            />
          )}
          {isSuperAdmin && (
            <SettingRow
              title={t.admin.aliasSection}
              description={t.admin.aliasExplain}
              value={domain.aliasOf ? t.admin.aliasOf(domain.aliasOf) : t.admin.ownDomain}
              action={<Button onClick={() => setEditingAlias(true)}>{t.admin.changeAlias}</Button>}
            />
          )}
        </div>
      )}
      {isSuperAdmin && (
        <div className={mergeClasses(styles.card, styles.danger)}>
          {(domain.status === 'ACTIVE' || domain.status === 'SUSPENDED') && (
            <SuspendRow name={domain.name} suspended={domain.status === 'SUSPENDED'} />
          )}
          <SettingRow
            title={t.admin.deleteDomain}
            description={t.admin.deleteDomainExplain}
            action={
              <Button data-tone={DANGER_TONE} onClick={() => setDeleting(true)}>
                {t.admin.deleteDomain}
              </Button>
            }
          />
        </div>
      )}
      {editingCatchAll && <CatchAllDialog domain={domain} onClose={() => setEditingCatchAll(false)} />}
      {editingAlias && <AliasOfDialog domain={domain} onClose={() => setEditingAlias(false)} />}
      {deleting && <DeleteDomainDialog name={domain.name} onClose={() => setDeleting(false)} />}
    </div>
  )
}

/** Stops a domain's mail, and undoes it from the same place. */
function SuspendRow({ name, suspended }: { readonly name: string; readonly suspended: boolean }) {
  const { t } = useI18n()
  const styles = useStyles()
  const update = useUpdateDomain(name)
  const [confirming, setConfirming] = useState(false)
  return (
    <SettingRow
      title={t.admin.suspendSection}
      description={t.admin.suspendDomainBody}
      action={
        suspended ? (
          <Button onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
            {t.admin.liftSuspension}
          </Button>
        ) : (
          <Button data-tone={DANGER_TONE} onClick={() => setConfirming(true)} disabled={update.isPending}>
            {t.admin.suspend}
          </Button>
        )
      }
    >
      {update.isError && (
        <MessageBar className={styles.error} intent="error">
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
    </SettingRow>
  )
}
