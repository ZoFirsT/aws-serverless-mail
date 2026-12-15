import { Field, Input } from '@fluentui/react-components'
import { useState } from 'react'
import { navigateTo } from '../navigation'
import { FormDialog } from './FormDialog'
import { useCreateDomain } from './queries'
import { formatAdminRoute, isHostname } from './routes'

/** As the API normalizes it: no spaces, lowercase, no trailing dot. */
function normalize(name: string): string {
  return name.trim().toLowerCase().replace(/\.$/, '')
}

interface AddDomainDialogProps {
  readonly onClose: () => void
}

/** Adds a domain; on success its DNS records are the next thing the admin needs. */
export function AddDomainDialog({ onClose }: AddDomainDialogProps) {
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
      title="Add domain"
      submitLabel="Add"
      pendingLabel="Adding"
      isPending={create.isPending}
      error={create.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label="Domain name"
        hint="SES sets up the domain's identity. You then publish its DNS records."
        validationMessage={invalid ? 'Enter a domain name, such as example.com.' : undefined}
      >
        <Input value={name} onChange={(_, data) => setName(data.value)} autoComplete="off" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
