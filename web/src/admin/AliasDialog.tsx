import { Field, Input, Textarea } from '@fluentui/react-components'
import { useState } from 'react'
import { usePutAlias } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { isLocalPart } from './routes'
import { localOf, parseTargets } from './rules'
import { useTabStyles } from './tabStyles'
import type { Alias, Viewer } from './types'
import { useI18n } from '../i18n/useI18n'

interface AliasDialogProps {
  readonly domain: string
  readonly viewer: Viewer
  /** The alias to edit; without it the dialog adds one. */
  readonly alias?: Alias
  readonly onClose: () => void
}

export function AliasDialog({ domain, viewer, alias, onClose }: AliasDialogProps) {
  const { t } = useI18n()
  const styles = useTabStyles()
  const put = usePutAlias(domain)
  const [local, setLocal] = useState(alias ? localOf(alias.email) : '')
  const [text, setText] = useState(alias ? alias.targets.join('\n') : '')
  const [localInvalid, setLocalInvalid] = useState(false)
  const [targetsError, setTargetsError] = useState<string | undefined>()

  function submit(): void {
    const name = local.trim().toLowerCase()
    const parsed = parseTargets(text, domain, viewer.isSuperAdmin, t.admin)
    setLocalInvalid(!isLocalPart(name))
    setTargetsError('error' in parsed ? parsed.error : undefined)
    if (!isLocalPart(name) || 'error' in parsed) {
      return
    }
    put.mutate({ local: name, targets: parsed.targets }, { onSuccess: onClose })
  }

  return (
    <FormDialog
      title={alias ? t.admin.aliases.editLabel(alias.email) : t.admin.aliases.add}
      submitLabel={t.common.save}
      pendingLabel={t.common.saving}
      isPending={put.isPending}
      error={put.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label={t.admin.aliases.name}
        validationMessage={localInvalid ? t.admin.aliases.localInvalid : undefined}
      >
        <Input
          value={local}
          onChange={(_, data) => setLocal(data.value)}
          contentAfter={{ children: `@${domain}`, className: styles.suffix, title: `@${domain}` }}
          disabled={alias !== undefined}
          autoComplete="off"
          spellCheck={false}
        />
      </Field>
      <Field
        label={t.admin.aliases.forwardTo}
        hint={viewer.isSuperAdmin ? t.admin.aliases.forwardHint : t.admin.aliases.forwardHintOn(domain)}
        validationMessage={targetsError}
      >
        <Textarea value={text} onChange={(_, data) => setText(data.value)} rows={4} resize="vertical" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
