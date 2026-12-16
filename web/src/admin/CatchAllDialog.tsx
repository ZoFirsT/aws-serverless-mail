import { Field, Input } from '@fluentui/react-components'
import { useState } from 'react'
import { FormDialog } from './FormDialog'
import { useUpdateDomain } from './queries'
import type { DomainSummary } from './types'
import { useI18n } from '../i18n/useI18n'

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

export function CatchAllDialog({ domain, onClose }: CatchAllDialogProps) {  const { t } = useI18n()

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
      title={t.admin.catchAllDialog.title}
      submitLabel={t.common.save}
      pendingLabel={t.common.saving}
      isPending={update.isPending}
      error={update.error}
      onSubmit={submit}
      onClose={onClose}
    >
      <Field
        label={t.admin.catchAllDialog.address}
        hint={t.admin.catchAllDialog.hint(domain.name)}
        validationMessage={invalid ? t.admin.catchAllDialog.invalid(domain.name) : undefined}
      >
        <Input type="email" value={address} onChange={(_, data) => setAddress(data.value)} autoComplete="off" spellCheck={false} />
      </Field>
    </FormDialog>
  )
}
