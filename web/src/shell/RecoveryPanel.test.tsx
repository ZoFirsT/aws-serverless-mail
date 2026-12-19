import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { RecoveryPanel } from './RecoveryPanel'

const PATH = '/api/settings/recovery'
const NONE = { data: { verified: false, pending: false }, meta: {} }
const PENDING = { data: { address: 'me@elsewhere.org', verified: false, pending: true }, meta: {} }
const ON = { data: { address: 'me@elsewhere.org', verified: true, pending: false }, meta: {} }

function renderPanel(api: ReturnType<typeof fakeApi>) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <RecoveryPanel open onClose={vi.fn()} />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
  return screen.findByRole('dialog', { name: 'Password recovery' })
}

describe('RecoveryPanel', () => {
  it('confirms an outside address with the code sent to it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ [PATH]: NONE, [`PUT ${PATH}`]: PENDING, [`POST ${PATH}/verify`]: ON })
    const dialog = await renderPanel(api)

    await user.type(await within(dialog).findByRole('textbox', { name: 'Recovery address' }), 'me@elsewhere.org{Enter}')
    expect(api.send).toHaveBeenCalledWith('PUT', PATH, { address: 'me@elsewhere.org' })
    await user.type(await within(dialog).findByRole('textbox', { name: 'Code' }), '01ab-cd23-wxyz{Enter}')

    expect(api.send).toHaveBeenCalledWith('POST', `${PATH}/verify`, { code: '01ABCD23WXYZ' })
    expect(await within(dialog).findByText('If you forget your password, a code goes to me@elsewhere.org.')).toBeInTheDocument()
  })

  it('warns that changing the address removes the one in use, and can remove it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ [PATH]: ON, [`DELETE ${PATH}`]: { data: null, meta: {} } })
    const dialog = await renderPanel(api)

    await user.click(await within(dialog).findByRole('button', { name: 'Change the address' }))
    expect(within(dialog).getByRole('status')).toHaveTextContent('removes me@elsewhere.org at once')
    await user.click(within(dialog).getByRole('button', { name: 'Back' }))
    await user.click(await within(dialog).findByRole('button', { name: 'Remove the address' }))

    expect(api.send).toHaveBeenCalledWith('DELETE', PATH)
    expect(await within(dialog).findByRole('textbox', { name: 'Recovery address' })).toHaveValue('')
  })

  it('refuses an address on the platform in plain words', async () => {
    const user = userEvent.setup()
    const dialog = await renderPanel(
      fakeApi({ [PATH]: NONE, [`PUT ${PATH}`]: new ApiError(400, 'recovery_hosted', 'use an address outside this platform') }),
    )

    await user.type(await within(dialog).findByRole('textbox', { name: 'Recovery address' }), 'me@example.net{Enter}')

    expect(await within(dialog).findByText(/Use one you can open when you cannot sign in here/)).toBeInTheDocument()
  })
})
