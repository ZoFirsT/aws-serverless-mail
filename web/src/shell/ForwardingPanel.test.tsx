import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { ForwardingPanel } from './ForwardingPanel'

const NONE = { data: { verified: false, pending: false }, meta: {} }
const PENDING = { data: { address: 'me@elsewhere.org', verified: false, pending: true }, meta: {} }
const ON = { data: { address: 'me@elsewhere.org', verified: true, pending: false }, meta: {} }

function renderPanel(api: ReturnType<typeof fakeApi>) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <ForwardingPanel open onClose={vi.fn()} />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
}

async function panel() {
  return screen.findByRole('dialog', { name: 'Forwarding' })
}

describe('ForwardingPanel', () => {
  it('sends a code to the address, then starts forwarding with it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': NONE, 'PUT /api/settings/forwarding': PENDING, 'POST /api/settings/forwarding/verify': ON })
    renderPanel(api)

    const dialog = await panel()
    await user.type(await within(dialog).findByRole('textbox', { name: 'Forward to' }), '  me@elsewhere.org ')
    await user.click(within(dialog).getByRole('button', { name: 'Send a code' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    const status = await within(dialog).findByText('We sent a code to me@elsewhere.org. Enter it here within an hour to start forwarding.')
    await waitFor(() => expect(within(dialog).getByRole('status')).toHaveFocus())
    expect(status).toBeInTheDocument()

    await user.type(within(dialog).getByRole('textbox', { name: 'Code' }), '01ab-cd23-wxyz')
    await user.click(within(dialog).getByRole('button', { name: 'Start forwarding' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/settings/forwarding/verify', { code: '01ABCD23WXYZ' })
    expect(await within(dialog).findByText('Forwarding new Inbox mail to me@elsewhere.org.')).toBeInTheDocument()
  })

  it('asks for a plain address before calling the API', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': NONE })
    renderPanel(api)

    const dialog = await panel()
    await user.type(await within(dialog).findByRole('textbox', { name: 'Forward to' }), 'not an address')

    expect(within(dialog).getByText('Enter one email address.')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Send a code' })).toBeDisabled()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('says why a code was refused, and can send a new one', async () => {
    const user = userEvent.setup()
    const api = fakeApi({
      '/api/settings/forwarding': PENDING,
      'POST /api/settings/forwarding/verify': new ApiError(400, 'wrong_code', 'the code is wrong, used up or expired; ask for a new one'),
      'PUT /api/settings/forwarding': PENDING,
    })
    renderPanel(api)

    const dialog = await panel()
    const code = await within(dialog).findByRole('textbox', { name: 'Code' })
    await user.type(code, '01AB-CD23')
    expect(within(dialog).getByText('The code is 12 letters and digits.')).toBeInTheDocument()
    await user.type(code, '-WXYZ')
    await user.click(within(dialog).getByRole('button', { name: 'Start forwarding' }))
    expect(await within(dialog).findByText('The code is wrong, used up or expired. Send a new one.')).toBeInTheDocument()
    expect(code).toHaveValue('')

    await user.click(within(dialog).getByRole('button', { name: 'Send a new code' }))
    expect(api.send).toHaveBeenLastCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    await waitFor(() => expect(within(dialog).queryByText('The code is wrong, used up or expired. Send a new one.')).not.toBeInTheDocument())
  })

  it('stops forwarding', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': ON, 'DELETE /api/settings/forwarding': { data: null, meta: {} } })
    renderPanel(api)

    const dialog = await panel()
    await user.click(await within(dialog).findByRole('button', { name: 'Stop forwarding' }))

    expect(api.send).toHaveBeenCalledWith('DELETE', '/api/settings/forwarding')
    expect(await within(dialog).findByRole('textbox', { name: 'Forward to' })).toHaveValue('')
  })

  it('changes the address from a running forward, warns it stops the old one, and can go back', async () => {
    const user = userEvent.setup()
    renderPanel(fakeApi({ '/api/settings/forwarding': ON }))

    const dialog = await panel()
    await user.click(await within(dialog).findByRole('button', { name: 'Change the address' }))

    await waitFor(() => expect(within(dialog).getByRole('textbox', { name: 'Forward to' })).toHaveValue('me@elsewhere.org'))
    expect(within(dialog).getByRole('status')).toHaveTextContent('stops forwarding to me@elsewhere.org until the new one is confirmed')
    await user.click(within(dialog).getByRole('button', { name: 'Back' }))
    expect(await within(dialog).findByText('Forwarding new Inbox mail to me@elsewhere.org.')).toBeInTheDocument()
  })

  it('takes a pasted code with spaces, and Enter submits it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': PENDING, 'POST /api/settings/forwarding/verify': ON })
    renderPanel(api)

    const dialog = await panel()
    const code = await within(dialog).findByRole('textbox', { name: 'Code' })
    await user.click(code)
    await user.paste(' 01AB CD23 WXYZ ')
    await user.keyboard('{Enter}')

    expect(api.send).toHaveBeenCalledWith('POST', '/api/settings/forwarding/verify', { code: '01ABCD23WXYZ' })
  })

  it('says why the platform stopped forwarding, and can confirm the address again', async () => {
    const user = userEvent.setup()
    const api = fakeApi({
      '/api/settings/forwarding': { data: { address: 'me@elsewhere.org', verified: false, pending: false, stopped: 'refused' }, meta: {} },
      'PUT /api/settings/forwarding': PENDING,
    })
    renderPanel(api)

    const dialog = await panel()
    expect(await within(dialog).findByText(/Forwarding to me@elsewhere\.org has stopped: the address does not take mail\./)).toBeInTheDocument()
    expect(within(dialog).getByRole('textbox', { name: 'Forward to' })).toHaveValue('me@elsewhere.org')
    await user.click(within(dialog).getByRole('button', { name: 'Send a code' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    expect(await within(dialog).findByRole('textbox', { name: 'Code' })).toBeInTheDocument()
  })

  it('says a refusal of too many codes in plain words', async () => {
    const user = userEvent.setup()
    renderPanel(fakeApi({ '/api/settings/forwarding': NONE, 'PUT /api/settings/forwarding': new ApiError(429, 'too_many', 'too many') }))

    const dialog = await panel()
    await user.type(await within(dialog).findByRole('textbox', { name: 'Forward to' }), 'me@elsewhere.org{Enter}')

    expect(await within(dialog).findByText('Too many codes today. Try again tomorrow.')).toBeInTheDocument()
  })
})
