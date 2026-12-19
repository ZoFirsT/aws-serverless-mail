import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { dayEnd, dayStart } from './vacationDates'
import { VacationPanel } from './VacationPanel'

const OFF = { data: { enabled: false, subject: '', text: '' }, meta: {} }

function renderPanel(api: ReturnType<typeof fakeApi>, onClose = vi.fn()) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <VacationPanel open onClose={onClose} />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
  return onClose
}

describe('VacationPanel', () => {
  it('turns the automatic reply on with a message and dates, and saves it', async () => {
    const user = userEvent.setup()
    const api = fakeApi({ '/api/settings/vacation': OFF, 'PUT /api/settings/vacation': { data: { enabled: true, subject: '', text: 'Away.' }, meta: {} } })
    const onClose = renderPanel(api)

    const panel = await screen.findByRole('dialog', { name: 'Automatic reply' })
    await user.click(await within(panel).findByRole('switch', { name: 'Reply automatically while I am away' }))
    await user.type(within(panel).getByRole('textbox', { name: 'Message' }), 'Away.')
    await user.type(within(panel).getByLabelText('First day'), '2026-12-20')
    await user.type(within(panel).getByLabelText('Last day'), '2027-01-02')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', '/api/settings/vacation', {
      enabled: true, subject: '', text: 'Away.', start: dayStart('2026-12-20'), end: dayEnd('2027-01-02'),
    })
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('shows what is saved and asks for a message before turning it on', async () => {
    const user = userEvent.setup()
    const saved = { enabled: true, subject: 'Away', text: 'Back soon.', start: dayStart('2026-12-20'), end: dayEnd('2027-01-02') }
    const api = fakeApi({ '/api/settings/vacation': { data: saved, meta: {} } })
    renderPanel(api)

    const panel = await screen.findByRole('dialog', { name: 'Automatic reply' })
    const text = await within(panel).findByRole('textbox', { name: 'Message' })
    expect(text).toHaveValue('Back soon.')
    expect(within(panel).getByRole('switch', { name: 'Reply automatically while I am away' })).toBeChecked()
    expect(within(panel).getByLabelText('First day')).toHaveValue('2026-12-20')
    expect(within(panel).getByLabelText('Last day')).toHaveValue('2027-01-02')

    await user.clear(text)
    expect(within(panel).getByText('Write the message to send.')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('refuses a last day before the first, and says why the API refused', async () => {
    const user = userEvent.setup()
    const api = fakeApi({
      '/api/settings/vacation': { data: { enabled: true, subject: '', text: 'Away.' }, meta: {} },
      'PUT /api/settings/vacation': new ApiError(400, 'bad_request', 'an automatic reply has a one-line subject'),
    })
    renderPanel(api)

    const panel = await screen.findByRole('dialog', { name: 'Automatic reply' })
    expect(await within(panel).findByRole('textbox', { name: 'Message' })).toHaveValue('Away.')
    await user.type(within(panel).getByLabelText('First day'), '2027-01-05')
    await user.type(within(panel).getByLabelText('Last day'), '2027-01-02')
    expect(within(panel).getByText('The last day is before the first.')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Save' })).toBeDisabled()

    await user.clear(within(panel).getByLabelText('Last day'))
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    expect(await within(panel).findByText('This could not be done: an automatic reply has a one-line subject.')).toBeInTheDocument()
  })

  it('turns a day into its start and the end of a last day into the next day’s start, in local time', () => {
    expect(new Date(dayStart('2026-12-20')).getDate()).toBe(20)
    const end = new Date(dayEnd('2027-01-02'))
    expect(end.getDate()).toBe(3)
    expect(end.getHours()).toBe(0)
  })
})
