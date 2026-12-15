import { Field, Input, Textarea } from '@fluentui/react-components'
import { useState } from 'react'
import { usePutAlias } from './directoryQueries'
import { FormDialog } from './FormDialog'
import { isLocalPart } from './routes'
import { parseTargets } from './rules'
import type { Alias, Viewer } from './types'

interface AliasDialogProps {
  readonly domain: string
  readonly viewer: Viewer
  /** The alias to edit; without it the dialog adds one. */
  readonly alias?: Alias
  readonly onClose: () => void
}

export function AliasDialog({ domain, viewer, alias, onClose }: AliasDialogProps) {
  const put = usePutAlias(domain)
  const [local, setLocal] = useState(alias ? alias.email.slice(0, alias.email.lastIndexOf('@')) : '')
  const [text, setText] = useState(alias ? alias.targets.join('\n') : '')
  const [localInvalid, setLocalInvalid] = useState(false)
  const [targetsError, setTargetsError] = useState<string | undefined>()

  function submit(): void {
    const name = local.trim().toLowerCase()
    const parsed = parseTargets(text, domain, viewer.isSuperAdmin)
    setLocalInvalid(!isLocalPart(name))
    setTargetsError('error' in parsed ? parsed.error : undefined)
    if (!isLocalPart(name) || 'error' in parsed) {
      return
    }
    put.mutate({ local: name, targets: parsed.targets }, { onSuccess: onClose })
  }

  return (
    <FormDialog
      title={alias ? `Edit ${alias.email}` : 'Add alias'}
      submitLabel="Save"
      pendingLabel="Saving"
      isPending={put.isPending}
      error={put.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label="Name"
        validationMessage={localInvalid ? 'Use lowercase letters and digits, joined by single . _ + or -.' : undefined}
      >
        <Input
          value={local}
          onChange={(_, data) => setLocal(data.value)}
          contentAfter={`@${domain}`}
          disabled={alias !== undefined}
          autoComplete="off"
          spellCheck={false}
        />
      </Field>
      <Field
        label="Forward to"
        hint={viewer.isSuperAdmin ? 'One address per line.' : `One address per line, on ${domain}.`}
        validationMessage={targetsError}
      >
        <Textarea value={text} onChange={(_, data) => setText(data.value)} rows={4} resize="vertical" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
