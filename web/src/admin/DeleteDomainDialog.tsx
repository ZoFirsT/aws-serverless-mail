import { Body1, Field, Input } from '@fluentui/react-components'
import { useState } from 'react'
import { navigateTo } from '../navigation'
import { FormDialog } from './FormDialog'
import { useDeleteDomain } from './queries'
import { formatAdminRoute } from './routes'
import { useI18n } from '../i18n/useI18n'

interface DeleteDomainDialogProps {
  readonly name: string
  readonly onClose: () => void
}

/** Deletes a domain for good, once the admin has typed its name. */
export function DeleteDomainDialog({ name, onClose }: DeleteDomainDialogProps) {
  const { t } = useI18n()
  const words = t.admin.deleteDomainDialog
  const remove = useDeleteDomain(name, () => {
    onClose()
    navigateTo(formatAdminRoute({ tab: 'overview' }))
  })
  const [typed, setTyped] = useState('')
  const [mismatch, setMismatch] = useState(false)

  function submit(): void {
    const matches = typed.trim().toLowerCase() === name
    setMismatch(!matches)
    if (matches) {
      remove.mutate()
    }
  }

  return (
    <FormDialog
      title={words.title(name)}
      submitLabel={t.admin.deleteDomain}
      pendingLabel={words.deleting}
      isPending={remove.isPending}
      error={remove.error}
      onSubmit={submit}
      onClose={onClose}
      destructive
    >
      <Body1>{words.body}</Body1>
      <Field label={words.confirm(name)} validationMessage={mismatch ? words.mismatch : undefined}>
        <Input
          value={typed}
          onChange={(_, data) => {
            setTyped(data.value)
            setMismatch(false)
          }}
          autoComplete="off"
          spellCheck={false}
        />
      </Field>
    </FormDialog>
  )
}
