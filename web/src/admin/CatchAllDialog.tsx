import {
  Button,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  Field,
  Input,
  MessageBar,
  MessageBarBody,
} from '@fluentui/react-components'
import { type FormEvent, useState } from 'react'
import { errorMessage } from '../api/client'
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

  function handleSubmit(event: FormEvent): void {
    event.preventDefault()
    const catchAll = address.trim().toLowerCase()
    if (!isCatchAll(catchAll, domain.name)) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    update.mutate({ catchAll }, { onSuccess: onClose })
  }

  return (
    <Dialog open onOpenChange={(_, data) => !data.open && !update.isPending && onClose()}>
      <DialogSurface>
        <form onSubmit={handleSubmit} noValidate>
          <DialogBody>
            <DialogTitle>Catch-all address</DialogTitle>
            <DialogContent>
              <Field
                label="Address"
                hint={`An existing mailbox or alias on ${domain.name}. Leave it empty for no catch-all.`}
                validationMessage={invalid ? `Enter an address on ${domain.name}, or leave it empty.` : undefined}
              >
                <Input
                  type="email"
                  value={address}
                  onChange={(_, data) => setAddress(data.value)}
                  autoComplete="off"
                  spellCheck={false}
                />
              </Field>
              {update.isError && (
                <MessageBar intent="error">
                  <MessageBarBody>{errorMessage(update.error)}</MessageBarBody>
                </MessageBar>
              )}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={onClose} disabled={update.isPending}>
                Cancel
              </Button>
              <Button appearance="primary" type="submit" disabled={update.isPending}>
                {update.isPending ? 'Saving' : 'Save'}
              </Button>
            </DialogActions>
          </DialogBody>
        </form>
      </DialogSurface>
    </Dialog>
  )
}
