import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import { ConfirmDialog } from './ConfirmDialog'

function Harness({ destructive = false }: { readonly destructive?: boolean }) {
  const [open, setOpen] = useState(false)
  return (
    <FluentProvider theme={webLightTheme}>
      <button type="button" onClick={() => setOpen(true)}>
        Delete
      </button>
      <ConfirmDialog
        open={open}
        title="Delete this?"
        confirmLabel="Delete for good"
        destructive={destructive}
        onConfirm={() => setOpen(false)}
        onCancel={() => setOpen(false)}
      >
        It cannot be undone.
      </ConfirmDialog>
    </FluentProvider>
  )
}

describe('ConfirmDialog', () => {
  it('asks as an alert dialog, with focus inside it', async () => {
    const user = userEvent.setup()
    render(<Harness />)

    await user.click(screen.getByRole('button', { name: 'Delete' }))

    const dialog = await screen.findByRole('alertdialog', { name: 'Delete this?' })
    expect(dialog).toHaveTextContent('It cannot be undone.')
    await waitFor(() => expect(dialog).toContainElement(document.activeElement as HTMLElement))
  })

  it.each(['Cancel', 'Delete for good'])('gives focus back to what had it when %s is chosen', async (choice) => {
    const user = userEvent.setup()
    render(<Harness />)
    const trigger = screen.getByRole('button', { name: 'Delete' })

    await user.click(trigger)
    await user.click(await screen.findByRole('button', { name: choice }))

    // Without it, focus is left on the page body: keyboard users lose their
    // place, and an open drawer behind the dialog stops being the active modal.
    await waitFor(() => expect(screen.queryByRole('alertdialog', { hidden: true })).not.toBeInTheDocument())
    expect(trigger).toHaveFocus()
  })

  it('marks the button of a change that destroys something, and no other', async () => {
    const user = userEvent.setup()
    const { unmount } = render(<Harness destructive />)
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect(await screen.findByRole('button', { name: 'Delete for good' })).toHaveAttribute('data-tone', 'danger')
    unmount()

    render(<Harness />)
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect(await screen.findByRole('button', { name: 'Delete for good' })).not.toHaveAttribute('data-tone')
  })
})
