import {
  Body1,
  Button,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
} from '@fluentui/react-components'
import { Add20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { errorMessage } from '../api/client'
import { ErrorState } from '../mail/ErrorState'
import { AliasDialog } from './AliasDialog'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useAliases, useDeleteAlias } from './directoryQueries'
import { useTabStyles } from './tabStyles'
import type { Alias, DomainSummary, Viewer } from './types'
import { localOf } from './rules'
import { SuspendedNotice } from './SuspendedNotice'
import { useI18n } from '../i18n/useI18n'
import { WideTable } from './WideTable'
import { ArrowForward48Regular } from '@fluentui/react-icons'
import { EmptyState } from '../ui/EmptyState'

interface AliasesTabProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
}

type Editing = { readonly kind: 'new' } | { readonly kind: 'edit'; readonly alias: Alias }

export function AliasesTab({ domain, viewer }: AliasesTabProps) {
  const { t } = useI18n()
  const styles = useTabStyles()
  const aliases = useAliases(domain.name)
  const remove = useDeleteAlias(domain.name)
  const [editing, setEditing] = useState<Editing | undefined>()
  const [deleting, setDeleting] = useState<Alias | undefined>()
  const canWrite = domain.status !== 'SUSPENDED'

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Body1 className={styles.hint}>{t.admin.aliases.hint}</Body1>
        {canWrite && (
          <Button appearance="primary" icon={<Add20Regular />} onClick={() => setEditing({ kind: 'new' })}>
            {t.admin.aliases.add}
          </Button>
        )}
      </div>
      {!canWrite && <SuspendedNotice />}
      {remove.isError && (
        <MessageBar intent="error">
          <MessageBarBody>
            {t.admin.aliases.notDeleted(`${remove.variables}@${domain.name}`)} {errorMessage(remove.error, t.errors)}
          </MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => remove.reset()}>
              {t.admin.dismiss}
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      {aliases.isPending && <Spinner label={t.admin.aliases.loading} />}
      {aliases.isError && <ErrorState error={aliases.error} onRetry={() => void aliases.refetch()} />}
      {aliases.data?.length === 0 && <EmptyState icon={<ArrowForward48Regular />}>{t.admin.aliases.none}</EmptyState>}
      {aliases.data && aliases.data.length > 0 && (
        <WideTable aria-label={t.admin.aliases.table} size="small">
          <TableHeader>
            <TableRow>
              <TableHeaderCell>{t.admin.aliases.alias}</TableHeaderCell>
              <TableHeaderCell>{t.admin.aliases.forwardsTo}</TableHeaderCell>
              <TableHeaderCell className={styles.actionsCell}>
                <span className={styles.muted}>{t.admin.actions}</span>
              </TableHeaderCell>
            </TableRow>
          </TableHeader>
          <TableBody>
            {aliases.data.map((alias) => (
              <TableRow key={alias.email}>
                <TableCell className={styles.wrap}>{alias.email}</TableCell>
                <TableCell className={styles.wrap} data-label={t.admin.aliases.forwardsTo} data-wide>
                  {alias.targets.join(', ')}
                </TableCell>
                <TableCell data-wide>
                  {canWrite && (
                    <div className={styles.actions}>
                      <Button size="small" aria-label={t.admin.aliases.editLabel(alias.email)} onClick={() => setEditing({ kind: 'edit', alias })}>
                        {t.admin.edit}
                      </Button>
                      <Button
                        size="small"
                        aria-label={t.admin.aliases.deleteLabel(alias.email)}
                        disabled={remove.isPending}
                        onClick={() => setDeleting(alias)}
                      >
                        {t.admin.delete}
                      </Button>
                    </div>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </WideTable>
      )}
      {editing && (
        <AliasDialog
          domain={domain.name}
          viewer={viewer}
          alias={editing.kind === 'edit' ? editing.alias : undefined}
          onClose={() => setEditing(undefined)}
        />
      )}
      <ConfirmDialog
        open={deleting !== undefined}
        title={t.admin.aliases.deleteTitle(deleting?.email ?? '')}
        destructive
        confirmLabel={t.admin.delete}
        onCancel={() => setDeleting(undefined)}
        onConfirm={() => {
          if (deleting) {
            remove.mutate(localOf(deleting.email))
          }
          setDeleting(undefined)
        }}
      >
        {t.admin.aliases.deleteBody}
      </ConfirmDialog>
    </div>
  )
}
