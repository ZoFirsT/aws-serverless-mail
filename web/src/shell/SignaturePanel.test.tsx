import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { SignaturePanel } from './SignaturePanel'

const SAVED = { data: { text: 'Hello\nACME', updatedAt: '2026-12-15T09:00:00Z' }, meta: {} }

function renderPanel(api: ReturnType<typeof fakeApi>, onClose = vi.fn()) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <SignaturePanel open onClose={onClose} />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
  return onClose
}

describe('SignaturePanel', () => {
  it('shows the saved signature, and saves a new one', async () => {
    const user = userEvent.setup()
    const api = fakeApi({
      '/api/settings/signature': { data: { text: 'Hello' }, meta: {} },
      'PUT /api/settings/signature': SAVED,
    })
    const onClose = renderPanel(api)

    const panel = await screen.findByRole('dialog', { name: 'Signature' })
    const box = within(panel).getByRole('textbox', { name: 'Signature' })
    await waitFor(() => expect(box).toHaveValue('Hello'))
    await user.type(box, '{Enter}ACME')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/signature', { text: 'Hello\nACME' })
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('says why the API refused, and keeps the text', async () => {
    const user = userEvent.setup()
    const refused = new ApiError(400, 'bad_request', 'a signature is plain text of at most 1000 characters on 20 lines')
    const api = fakeApi({ '/api/settings/signature': { data: { text: '' }, meta: {} }, 'PUT /api/settings/signature': refused })
    renderPanel(api)

    const panel = await screen.findByRole('dialog', { name: 'Signature' })
    const box = within(panel).getByRole('textbox', { name: 'Signature' })
    await waitFor(() => expect(box).toBeEnabled())
    await user.type(box, 'Hi')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))

    expect(await within(panel).findByText(/at most 1000 characters/)).toBeInTheDocument()
    expect(box).toHaveValue('Hi')
  })

  it('counts the characters left before the limit', async () => {
    const user = userEvent.setup()
    renderPanel(fakeApi({ '/api/settings/signature': { data: { text: '' }, meta: {} } }))

    const panel = await screen.findByRole('dialog', { name: 'Signature' })
    const box = within(panel).getByRole('textbox', { name: 'Signature' })
    await waitFor(() => expect(box).toBeEnabled())
    await user.type(box, 'abc')

    expect(within(panel).getByText('997 characters left')).toHaveAttribute('aria-live', 'polite')
  })

  it('says what to fix before asking the API', async () => {
    const user = userEvent.setup()
    renderPanel(fakeApi({ '/api/settings/signature': { data: { text: '' }, meta: {} } }))

    const panel = await screen.findByRole('dialog', { name: 'Signature' })
    const box = within(panel).getByRole('textbox', { name: 'Signature' })
    await waitFor(() => expect(box).toBeEnabled())
    await user.type(box, '{Enter}'.repeat(20) + 'x')
    expect(within(panel).getByText('At most 20 lines.')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeDisabled()

    await user.clear(box)
    await user.type(box, 'Alice{Enter}> quoted')
    expect(within(panel).getByText('A line cannot start with ">", which reads as a quote.')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('cannot be edited when the signature does not load', async () => {
    renderPanel(fakeApi({ '/api/settings/signature': new ApiError(503, 'unavailable', 'try again later') }))

    const panel = await screen.findByRole('dialog', { name: 'Signature' })

    expect(await within(panel).findByText(/Try again later/)).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
