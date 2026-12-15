import {
  Body1,
  Button,
  MessageBar,
  MessageBarActions,
  MessageBarBody,
  Spinner,
  Table,
  TableBody,
  TableCell,
  TableHeader,
  TableHeaderCell,
  TableRow,
} from '@fluentui/react-components'
import { Add20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { ErrorState } from '../mail/ErrorState'
import { AliasDialog } from './AliasDialog'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useAliases, useDeleteAlias } from './directoryQueries'
import { adminErrorMessage } from './labels'
import { useTabStyles } from './tabStyles'
import type { Alias, DomainSummary, Viewer } from './types'
import { localOf } from './rules'
import { SuspendedNotice } from './SuspendedNotice'

interface AliasesTabProps {
  readonly domain: DomainSummary
  readonly viewer: Viewer
}

type Editing = { readonly kind: 'new' } | { readonly kind: 'edit'; readonly alias: Alias }

export function AliasesTab({ domain, viewer }: AliasesTabProps) {
  const styles = useTabStyles()
  const aliases = useAliases(domain.name)
  const remove = useDeleteAlias(domain.name)
  const [editing, setEditing] = useState<Editing | undefined>()
  const [deleting, setDeleting] = useState<Alias | undefined>()
  const canWrite = domain.status !== 'SUSPENDED'

  return (
    <div className={styles.stack}>
      <div className={styles.toolbar}>
        <Body1 className={styles.hint}>An alias forwards mail to one or more addresses.</Body1>
        {canWrite && (
          <Button appearance="primary" icon={<Add20Regular />} onClick={() => setEditing({ kind: 'new' })}>
            Add alias
          </Button>
        )}
      </div>
      {!canWrite && <SuspendedNotice />}
      {remove.isError && (
        <MessageBar intent="error">
          <MessageBarBody>
            {remove.variables}@{domain.name} was not deleted. {adminErrorMessage(remove.error)}
          </MessageBarBody>
          <MessageBarActions>
            <Button size="small" onClick={() => remove.reset()}>
              Dismiss
            </Button>
          </MessageBarActions>
        </MessageBar>
      )}
      {aliases.isPending && <Spinner label="Loading aliases" />}
      {aliases.isError && <ErrorState error={aliases.error} onRetry={() => void aliases.refetch()} />}
      {aliases.data?.length === 0 && <Body1 className={styles.muted}>No aliases yet.</Body1>}
      {aliases.data && aliases.data.length > 0 && (
        <Table aria-label="Aliases" size="small">
          <TableHeader>
            <TableRow>
              <TableHeaderCell>Alias</TableHeaderCell>
              <TableHeaderCell>Forwards to</TableHeaderCell>
              <TableHeaderCell className={styles.actionsCell}>
                <span className={styles.muted}>Actions</span>
              </TableHeaderCell>
            </TableRow>
          </TableHeader>
          <TableBody>
            {aliases.data.map((alias) => (
              <TableRow key={alias.email}>
                <TableCell className={styles.wrap}>{alias.email}</TableCell>
                <TableCell className={styles.wrap}>{alias.targets.join(', ')}</TableCell>
                <TableCell>
                  {canWrite && (
                    <div className={styles.actions}>
                      <Button size="small" aria-label={`Edit ${alias.email}`} onClick={() => setEditing({ kind: 'edit', alias })}>
                        Edit
                      </Button>
                      <Button
                        size="small"
                        aria-label={`Delete ${alias.email}`}
                        disabled={remove.isPending}
                        onClick={() => setDeleting(alias)}
                      >
                        Delete
                      </Button>
                    </div>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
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
        title={`Delete ${deleting?.email ?? ''}?`}
        confirmLabel="Delete"
        onCancel={() => setDeleting(undefined)}
        onConfirm={() => {
          if (deleting) {
            remove.mutate(localOf(deleting.email))
          }
          setDeleting(undefined)
        }}
      >
        Mail to the alias is no longer forwarded. If the domain has a catch-all, mail goes there instead.
      </ConfirmDialog>
    </div>
  )
}
