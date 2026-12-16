import { Field, Select } from '@fluentui/react-components'
import { useState } from 'react'
import { FormDialog } from './FormDialog'
import { useDomains, useUpdateDomain } from './queries'
import type { DomainSummary } from './types'
import { useI18n } from '../i18n/useI18n'

interface AliasOfDialogProps {
  readonly domain: DomainSummary
  readonly onClose: () => void
}

/**
 * Makes a domain an alias of another hosted domain, so mail to name@domain
 * goes to name@target, or a domain of its own again (super admins). Only
 * primary domains are offered: aliases never chain.
 */
export function AliasOfDialog({ domain, onClose }: AliasOfDialogProps) {
  const { t } = useI18n()
  const words = t.admin.aliasOfDialog
  const update = useUpdateDomain(domain.name)
  const domains = useDomains()
  const [target, setTarget] = useState(domain.aliasOf ?? '')
  const targets = (domains.data ?? []).filter((d) => d.name !== domain.name && d.type === 'PRIMARY' && !d.aliasOf)

  return (
    <FormDialog
      title={words.title}
      submitLabel={t.common.save}
      pendingLabel={t.common.saving}
      isPending={update.isPending}
      error={update.error}
      onSubmit={() => update.mutate({ aliasOf: target }, { onSuccess: onClose })}
      onClose={onClose}
    >
      <Field label={words.target} hint={words.hint(domain.name)}>
        <Select value={target} onChange={(_, data) => setTarget(data.value)}>
          <option value="">{words.none}</option>
          {targets.map((d) => (
            <option key={d.name} value={d.name}>
              {d.name}
            </option>
          ))}
        </Select>
      </Field>
    </FormDialog>
  )
}
