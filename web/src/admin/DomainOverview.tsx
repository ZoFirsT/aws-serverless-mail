import {
  Body1,
  Button,
  Caption1,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  MessageBar,
  MessageBarBody,
  Subtitle2,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { useState } from 'react'
import { errorMessage } from '../api/client'
import { CatchAllDialog } from './CatchAllDialog'
import { statusLabel, typeLabel } from './labels'
import { useUpdateDomain } from './queries'
import type { DomainDetail } from './types'

const useStyles = makeStyles({
  sections: { display: 'grid', gap: tokens.spacingVerticalXXL, maxWidth: '720px' },
  section: { display: 'grid', gap: tokens.spacingVerticalS, justifyItems: 'start' },
  row: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM, flexWrap: 'wrap' },
  muted: { color: tokens.colorNeutralForeground3 },
})

interface DomainOverviewProps {
  readonly detail: DomainDetail
  readonly isSuperAdmin: boolean
}

export function DomainOverview({ detail, isSuperAdmin }: DomainOverviewProps) {
  const styles = useStyles()
  const { domain } = detail
  const [editingCatchAll, setEditingCatchAll] = useState(false)
  // Only super admins may change a suspended domain.
  const canEdit = isSuperAdmin || domain.status !== 'SUSPENDED'

  return (
    <div className={styles.sections}>
      <section className={styles.section} aria-labelledby="domain-status">
        <Subtitle2 as="h2" id="domain-status">
          Status
        </Subtitle2>
        <Body1>
          {statusLabel(domain.status).text} · {typeLabel(domain)}
        </Body1>
        {isSuperAdmin && <StatusActions detail={detail} />}
      </section>
      <section className={styles.section} aria-labelledby="domain-catch-all">
        <Subtitle2 as="h2" id="domain-catch-all">
          Catch-all
        </Subtitle2>
        <Caption1 className={styles.muted}>Mail to an address on the domain that does not exist goes here.</Caption1>
        <div className={styles.row}>
          <Body1>{domain.catchAll ?? <span className={styles.muted}>None</span>}</Body1>
          <Button size="small" disabled={!canEdit} onClick={() => setEditingCatchAll(true)}>
            Change catch-all
          </Button>
        </div>
      </section>
      {editingCatchAll && <CatchAllDialog domain={domain} onClose={() => setEditingCatchAll(false)} />}
    </div>
  )
}

/** Suspend an active domain, lift a suspension, or activate a domain SES has verified. */
function StatusActions({ detail }: { readonly detail: DomainDetail }) {
  const styles = useStyles()
  const { name, status } = detail.domain
  const update = useUpdateDomain(name)
  const [confirming, setConfirming] = useState(false)

  return (
    <>
      <div className={styles.row}>
        {status === 'ACTIVE' && (
          <Button onClick={() => setConfirming(true)} disabled={update.isPending}>
            Suspend
          </Button>
        )}
        {status === 'SUSPENDED' && (
          <Button onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
            Lift suspension
          </Button>
        )}
        {status !== 'ACTIVE' && status !== 'SUSPENDED' && (
          <>
            <Button appearance="primary" onClick={() => update.mutate({ status: 'ACTIVE' })} disabled={update.isPending}>
              Activate
            </Button>
            <Caption1 className={styles.muted}>Activate once the DNS records are published and SES has verified them.</Caption1>
          </>
        )}
      </div>
      {update.isError && (
        <MessageBar intent="error">
          <MessageBarBody>{errorMessage(update.error)}</MessageBarBody>
        </MessageBar>
      )}
      <Dialog modalType="alert" open={confirming} onOpenChange={(_, data) => setConfirming(data.open)}>
        <DialogSurface>
          <DialogBody>
            <DialogTitle>Suspend {name}?</DialogTitle>
            <DialogContent>
              Mail to the domain stops being delivered, and its admins can no longer change it. You can lift the suspension
              later.
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setConfirming(false)}>
                Cancel
              </Button>
              <Button
                appearance="primary"
                onClick={() => {
                  setConfirming(false)
                  update.mutate({ status: 'SUSPENDED' })
                }}
              >
                Suspend
              </Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </>
  )
}
