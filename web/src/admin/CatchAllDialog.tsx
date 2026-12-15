import { Field, Input } from '@fluentui/react-components'
import { useState } from 'react'
import { FormDialog } from './FormDialog'
import { useUpdateDomain } from './queries'
import type { DomainSummary } from './types'

/** "" (no catch-all) or one address on the domain; the API checks that it exists. */
function isCatchAll(address: string, domain: string): boolean {
  if (address === '') {
    return true
  }
  const at = address.lastIndexOf('@')
  return at > 0 && !/\s/.test(address) && address.slice(at + 1) === domain
}

interface CatchAllDialogProps {
  readonly domain: DomainSummary
  readonly onClose: () => void
}

export function CatchAllDialog({ domain, onClose }: CatchAllDialogProps) {
  const update = useUpdateDomain(domain.name)
  const [address, setAddress] = useState(domain.catchAll ?? '')
  const [invalid, setInvalid] = useState(false)

  function submit(): void {
    const catchAll = address.trim().toLowerCase()
    if (!isCatchAll(catchAll, domain.name)) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    update.mutate({ catchAll }, { onSuccess: onClose })
  }

  return (
    <FormDialog
      title="Catch-all address"
      submitLabel="Save"
      pendingLabel="Saving"
      isPending={update.isPending}
      error={update.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label="Address"
        hint={`An existing mailbox or alias on ${domain.name}. Leave it empty for no catch-all.`}
        validationMessage={invalid ? `Enter an address on ${domain.name}, or leave it empty.` : undefined}
      >
        <Input type="email" value={address} onChange={(_, data) => setAddress(data.value)} autoComplete="off" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
