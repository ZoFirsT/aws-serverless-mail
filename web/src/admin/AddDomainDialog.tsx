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
import { navigateTo } from '../navigation'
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

  function handleSubmit(event: FormEvent): void {
    event.preventDefault()
    const domain = normalize(name)
    if (!isHostname(domain)) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    create.mutate(domain, {
      onSuccess: (detail) => {
        onClose()
        navigateTo(formatAdminRoute({ domain: detail.domain.name, tab: 'dns' }))
      },
    })
  }

  return (
    <Dialog open onOpenChange={(_, data) => !data.open && !create.isPending && onClose()}>
      <DialogSurface>
        <form onSubmit={handleSubmit}>
          <DialogBody>
            <DialogTitle>Add domain</DialogTitle>
            <DialogContent>
              <Field
                label="Domain name"
                hint="SES sets up the domain's identity. You then publish its DNS records."
                validationMessage={invalid ? 'Enter a domain name, such as example.com.' : undefined}
              >
                <Input value={name} onChange={(_, data) => setName(data.value)} autoComplete="off" spellCheck={false} />
              </Field>
              {create.isError && (
                <MessageBar intent="error">
                  <MessageBarBody>{errorMessage(create.error)}</MessageBarBody>
                </MessageBar>
              )}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={onClose} disabled={create.isPending}>
                Cancel
              </Button>
              <Button appearance="primary" type="submit" disabled={create.isPending}>
                {create.isPending ? 'Adding' : 'Add'}
              </Button>
            </DialogActions>
          </DialogBody>
        </form>
      </DialogSurface>
    </Dialog>
  )
}
