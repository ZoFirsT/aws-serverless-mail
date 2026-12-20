import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { IDENTITIES_KEY } from '../api/queries'
import { fakeApi } from '../test/fakes'
import { SenderNamePanel } from './SenderNamePanel'

const PUT = 'PUT /api/settings/sender-name'

function identities(name?: string) {
  return {
    data: [
      { address: 'hello@example.net', kind: 'mailbox', ...(name && { name }) },
      { address: 'sales@example.net', kind: 'alias', ...(name && { name }) },
    ],
    meta: {},
  }
}

async function renderPanel(api: ReturnType<typeof fakeApi>) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const onClose = vi.fn()
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <SenderNamePanel open onClose={onClose} />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
  const panel = within(await screen.findByRole('dialog', { name: 'Sender name' }))
  return { queryClient, onClose, panel, box: panel.getByRole('textbox', { name: 'Your name' }) }
}

describe('SenderNamePanel', () => {
  it('shows the saved name, saves a new one, and gives it to every address at once', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/identities': identities('Old Name'), [PUT]: { data: { name: 'New Name' }, meta: {} } })
    const { queryClient, onClose, panel, box } = await renderPanel(api)
    await waitFor(() => expect(box).toHaveValue('Old Name'))

    await user.clear(box)
    await user.type(box, 'New  Name')
    expect(panel.getByText('New Name <hello@example.net>')).toBeInTheDocument()
    await user.click(panel.getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/sender-name', { name: 'New Name' })
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    // The next message goes out under it, without a reload.
    expect(queryClient.getQueryData(IDENTITIES_KEY)).toEqual(identities('New Name').data)
  })

  it('does not let a list asked for before the save bring the old name back', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/identities': identities('Old Name'), [PUT]: { data: { name: 'New Name' }, meta: {} } })
    const { queryClient, onClose, panel, box } = await renderPanel(api)
    await waitFor(() => expect(box).toHaveValue('Old Name'))
    let answer: (list: unknown) => void = () => {}
    api.get.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    void queryClient.refetchQueries({ queryKey: IDENTITIES_KEY })

    await user.clear(box)
    await user.type(box, 'New Name')
    await user.click(panel.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    await act(async () => answer(identities('Old Name')))

    expect(queryClient.getQueryData(IDENTITIES_KEY)).toEqual(identities('New Name').data)
  })

  it('saves with Enter, and an empty name leaves only the address', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/identities': identities('Old Name'), [PUT]: { data: { name: '' }, meta: {} } })
    const { onClose, panel, box } = await renderPanel(api)
    await waitFor(() => expect(box).toHaveValue('Old Name'))

    await user.clear(box)
    expect(panel.getByText('hello@example.net')).toBeInTheDocument()
    await user.type(box, '{Enter}')

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/sender-name', { name: '' })
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('says what to fix before asking the API', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/identities': identities() })
    const { panel, box } = await renderPanel(api)
    await waitFor(() => expect(box).toBeEnabled())

    await user.type(box, 'x'.repeat(65) + '{Enter}')
    expect(panel.getByText(/Name too long \(at most 64 characters\)/)).toBeInTheDocument()
    expect(panel.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('says why the API refused, and keeps the name', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/identities': identities(), [PUT]: new ApiError(400, 'bad_request', 'a sender name is at most 64 characters') })
    const { onClose, panel, box } = await renderPanel(api)
    await waitFor(() => expect(box).toBeEnabled())

    await user.type(box, 'Alice{Enter}')

    expect(await panel.findByText(/a sender name is at most 64 characters/)).toBeInTheDocument()
    expect(box).toHaveValue('Alice')
    expect(onClose).not.toHaveBeenCalled()
  })

  it('cannot be saved until the saved name is known', async () => {
    const { panel, box } = await renderPanel(fakeApi({ '/api/identities': new ApiError(503, 'unavailable', 'try again later') }))

    expect(await panel.findByText(/Try again later/)).toBeInTheDocument()
    expect(box).toBeDisabled()
    expect(panel.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
