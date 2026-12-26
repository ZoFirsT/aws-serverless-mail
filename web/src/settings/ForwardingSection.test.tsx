import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { ForwardingSection } from './ForwardingSection'

const NONE = { data: { verified: false, pending: false }, meta: {} }
const PENDING = { data: { address: 'me@elsewhere.org', verified: false, pending: true }, meta: {} }
const ON = { data: { address: 'me@elsewhere.org', verified: true, pending: false }, meta: {} }

function renderCard(api: ReturnType<typeof fakeApi>) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <ForwardingSection />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
}

async function card() {
  return screen.findByRole('region', { name: 'Forwarding' })
}

describe('ForwardingSection', () => {
  it('sends a code to the address, then starts forwarding with it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': NONE, 'PUT /api/settings/forwarding': PENDING, 'POST /api/settings/forwarding/verify': ON })
    renderCard(api)

    const shown = await card()
    await user.type(await within(shown).findByRole('textbox', { name: 'Forward to' }), '  me@elsewhere.org ')
    await user.click(within(shown).getByRole('button', { name: 'Send a code' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    const status = await within(shown).findByText('We sent a code to me@elsewhere.org. Enter it here within an hour to start forwarding.')
    await waitFor(() => expect(within(shown).getByRole('status')).toHaveFocus())
    expect(status).toBeInTheDocument()

    await user.type(within(shown).getByRole('textbox', { name: 'Code' }), '01ab-cd23-wxyz')
    await user.click(within(shown).getByRole('button', { name: 'Start forwarding' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/settings/forwarding/verify', { code: '01ABCD23WXYZ' })
    expect(await within(shown).findByText('Forwarding new Inbox mail to me@elsewhere.org.')).toBeInTheDocument()
  })

  it('asks for a plain address before calling the API', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': NONE })
    renderCard(api)

    const shown = await card()
    await user.type(await within(shown).findByRole('textbox', { name: 'Forward to' }), 'not an address')

    expect(within(shown).getByText('Enter one email address.')).toBeInTheDocument()
    expect(within(shown).getByRole('button', { name: 'Send a code' })).toBeDisabled()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('says why a code was refused, and can send a new one', async () => {
    const user = userEvent.setup()
    const api = fakeApi({
      '/api/settings/forwarding': PENDING,
      'POST /api/settings/forwarding/verify': new ApiError(400, 'wrong_code', 'the code is wrong, used up or expired; ask for a new one'),
      'PUT /api/settings/forwarding': PENDING,
    })
    renderCard(api)

    const shown = await card()
    const code = await within(shown).findByRole('textbox', { name: 'Code' })
    await user.type(code, '01AB-CD23')
    expect(within(shown).getByText('The code is 12 letters and digits.')).toBeInTheDocument()
    await user.type(code, '-WXYZ')
    await user.click(within(shown).getByRole('button', { name: 'Start forwarding' }))
    expect(await within(shown).findByText('The code is wrong, used up or expired. Send a new one.')).toBeInTheDocument()
    expect(code).toHaveValue('')

    await user.click(within(shown).getByRole('button', { name: 'Send a new code' }))
    expect(api.send).toHaveBeenLastCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    await waitFor(() => expect(within(shown).queryByText('The code is wrong, used up or expired. Send a new one.')).not.toBeInTheDocument())
  })

  it('stops forwarding', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': ON, 'DELETE /api/settings/forwarding': { data: null, meta: {} } })
    renderCard(api)

    const shown = await card()
    await user.click(await within(shown).findByRole('button', { name: 'Stop forwarding' }))

    expect(api.send).toHaveBeenCalledWith('DELETE', '/api/settings/forwarding')
    expect(await within(shown).findByRole('textbox', { name: 'Forward to' })).toHaveValue('')
  })

  it('changes the address from a running forward, warns it stops the old one, and can go back', async () => {
    const user = userEvent.setup()
    renderCard(fakeApi({ '/api/settings/forwarding': ON }))

    const shown = await card()
    await user.click(await within(shown).findByRole('button', { name: 'Change the address' }))

    await waitFor(() => expect(within(shown).getByRole('textbox', { name: 'Forward to' })).toHaveValue('me@elsewhere.org'))
    expect(within(shown).getByRole('status')).toHaveTextContent('stops forwarding to me@elsewhere.org until the new one is confirmed')
    await user.click(within(shown).getByRole('button', { name: 'Back' }))
    expect(await within(shown).findByText('Forwarding new Inbox mail to me@elsewhere.org.')).toBeInTheDocument()
  })

  it('takes a pasted code with spaces, and Enter submits it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/forwarding': PENDING, 'POST /api/settings/forwarding/verify': ON })
    renderCard(api)

    const shown = await card()
    const code = await within(shown).findByRole('textbox', { name: 'Code' })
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
    renderCard(api)

    const shown = await card()
    expect(await within(shown).findByText(/Forwarding to me@elsewhere\.org has stopped: the address does not take mail\./)).toBeInTheDocument()
    expect(within(shown).getByRole('textbox', { name: 'Forward to' })).toHaveValue('me@elsewhere.org')
    await user.click(within(shown).getByRole('button', { name: 'Send a code' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/forwarding', { address: 'me@elsewhere.org' })
    expect(await within(shown).findByRole('textbox', { name: 'Code' })).toBeInTheDocument()
  })

  it('says a refusal of too many codes in plain words', async () => {
    const user = userEvent.setup()
    renderCard(fakeApi({ '/api/settings/forwarding': NONE, 'PUT /api/settings/forwarding': new ApiError(429, 'too_many', 'too many') }))

    const shown = await card()
    await user.type(await within(shown).findByRole('textbox', { name: 'Forward to' }), 'me@elsewhere.org{Enter}')

    expect(await within(shown).findByText('Too many codes today. Try again tomorrow.')).toBeInTheDocument()
  })
})
