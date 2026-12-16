import { Field, Input } from '@fluentui/react-components'
import { useState } from 'react'
import { navigateTo } from '../navigation'
import { FormDialog } from './FormDialog'
import { useCreateDomain } from './queries'
import { formatAdminRoute, isHostname } from './routes'
import { useI18n } from '../i18n/useI18n'

/** As the API normalizes it: no spaces, lowercase, no trailing dot. */
function normalize(name: string): string {
  return name.trim().toLowerCase().replace(/\.$/, '')
}

interface AddDomainDialogProps {
  readonly onClose: () => void
}

/** Adds a domain; on success its DNS records are the next thing the admin needs. */
export function AddDomainDialog({ onClose }: AddDomainDialogProps) {
  const { t } = useI18n()
  const create = useCreateDomain()
  const [name, setName] = useState('')
  const [invalid, setInvalid] = useState(false)

  function submit(): void {
    const domain = normalize(name)
    if (!isHostname(domain)) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    create.mutate(domain, {
      onSuccess: () => {
        onClose()
        navigateTo(formatAdminRoute({ domain, tab: 'dns' }))
      },
    })
  }

  return (
    <FormDialog
      title={t.admin.addDomain}
      submitLabel={t.admin.add}
      pendingLabel={t.admin.adding}
      isPending={create.isPending}
      error={create.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label={t.admin.domainName}
        hint={t.admin.domainNameHint}
        validationMessage={invalid ? t.admin.domainNameInvalid : undefined}
      >
        <Input value={name} onChange={(_, data) => setName(data.value)} autoComplete="off" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
