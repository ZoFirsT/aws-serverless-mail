import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { NOTIFICATIONS_KEY } from '../api/queries'
import type { Notifications } from '../api/types'
import { thisDeviceId } from '../push'
import { fakeApi } from '../test/fakes'
import { ENDPOINT, fakePush, removePush } from '../test/fakePush'
import { NotificationsSection } from './NotificationsSection'

const PATH = '/api/settings/notifications'
const NONE: Notifications = { hideSubject: false, onlyFrom: [], quiet: null, publicKey: 'the-public-key', devices: [] }
const PHONE = { id: 'phone', name: 'Safari, iPhone', addedAt: '2026-12-01T03:00:00Z' }
const answer = (data: unknown) => ({ data, meta: {} })

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  removePush()
  localStorage.clear()
})

async function renderSection(routes: Parameters<typeof fakeApi>[0], cached?: Notifications) {
  const api = fakeApi(routes)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 30_000 } } })
  if (cached) {
    client.setQueryData(NOTIFICATIONS_KEY, cached)
  }
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={client}>
        <ApiProvider api={api}>
          <NotificationsSection userId="u1" />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
  return { api, panel: within(document.body) }
}

const HERE = { name: 'Notify me of new mail on this device' }

describe('NotificationsSection', () => {
  it('starts from what is saved now, not from what this browser saw before', async () => {
    fakePush()
    const { panel } = await renderSection({ [PATH]: answer({ ...NONE, hideSubject: true }) }, NONE)
    expect(await panel.findByRole('switch', { name: 'Hide the sender and the subject' })).toBeChecked()
  })
})

describe('NotificationsSection devices', () => {
  it('turns this device on, then off', async () => {
    const user = userEvent.setup()
    const push = fakePush()
    const routes: Parameters<typeof fakeApi>[0] = { [PATH]: answer(NONE), [`POST ${PATH}/devices`]: answer({}) }
    const { api, panel } = await renderSection(routes)
    const here = await panel.findByRole('switch', HERE)
    await waitFor(() => expect(here).toBeEnabled())
    expect(here).not.toBeChecked()

    // The list has the device once it is added.
    const added = { id: '', name: 'Browser', addedAt: '2026-12-20T03:00:00Z' }
    push.pushManager.subscribe.mockImplementationOnce(async (options) => {
      const subscription = await push.pushManager.subscribe(options)
      routes[PATH] = answer({ ...NONE, devices: [{ ...added, id: await thisDeviceId() }] })
      return subscription
    })
    await user.click(here)

    await waitFor(() => expect(here).toBeChecked())
    expect(api.send).toHaveBeenCalledWith('POST', `${PATH}/devices`, expect.objectContaining({ endpoint: ENDPOINT, p256dh: 'the-key', auth: 'the-secret' }))
    expect(panel.queryByRole('list', { name: 'Other devices' })).not.toBeInTheDocument()

    const id = await thisDeviceId()
    routes[`DELETE ${PATH}/devices/${id}`] = answer(undefined)
    routes[PATH] = answer(NONE)
    await waitFor(() => expect(here).toBeEnabled())
    await user.click(here)

    await waitFor(() => expect(here).not.toBeChecked())
    expect(push.isSubscribed()).toBe(false)
    expect(api.send).toHaveBeenCalledWith('DELETE', `${PATH}/devices/${id}`)
  })

  it('ends the subscription again when the API refuses the device', async () => {
    const user = userEvent.setup()
    const push = fakePush()
    const { panel } = await renderSection({ [PATH]: answer(NONE), [`POST ${PATH}/devices`]: new ApiError(409, 'too_many_devices', 'at most 10') })
    const here = await panel.findByRole('switch', HERE)
    await waitFor(() => expect(here).toBeEnabled())

    await user.click(here)

    expect(await panel.findByText(/At most 10 devices/)).toBeInTheDocument()
    expect(push.isSubscribed()).toBe(false)
    expect(here).not.toBeChecked()
  })

  it('says how to allow them once the user said no', async () => {
    const user = userEvent.setup()
    const push = fakePush({ answer: 'denied' })
    const { api, panel } = await renderSection({ [PATH]: answer(NONE) })
    const here = await panel.findByRole('switch', HERE)
    await waitFor(() => expect(here).toBeEnabled())

    await user.click(here)

    expect(await panel.findByRole('alert')).toHaveTextContent(/blocks notifications from this site/)
    // The switch stays, with the focus, for another try.
    expect(here).toHaveFocus()
    expect(push.pushManager.subscribe).not.toHaveBeenCalled()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('removes another device', async () => {
    const user = userEvent.setup()
    fakePush()
    const routes = { [PATH]: answer({ ...NONE, devices: [PHONE] }), [`DELETE ${PATH}/devices/phone`]: answer(undefined) }
    const { api, panel } = await renderSection(routes)
    const others = within(await panel.findByRole('list', { name: 'Other devices' }))
    expect(others.getByText('Safari, iPhone (since 1 Dec 2026)')).toBeInTheDocument()

    routes[PATH] = answer(NONE)
    await user.click(others.getByRole('button', { name: 'Remove Safari, iPhone' }))

    await waitFor(() => expect(panel.queryByText(/Safari, iPhone/)).not.toBeInTheDocument())
    expect(api.send).toHaveBeenCalledWith('DELETE', `${PATH}/devices/phone`)
  })

  it('shows an iPhone how to install the app, and says when a browser cannot', async () => {
    const agent = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X)')
    const iphone = await renderSection({ [PATH]: answer(NONE) })
    expect(await iphone.panel.findByText(/choose Add to Home Screen/)).toBeInTheDocument()
    // The step names the icon as the install manifest labels it.
    expect(iphone.panel.getByText(/Open Paravion from the Home Screen/)).toBeInTheDocument()
    expect(iphone.panel.queryByRole('switch', HERE)).not.toBeInTheDocument()
    document.body.replaceChildren()

    agent.mockReturnValue('an old browser')
    const old = await renderSection({ [PATH]: answer(NONE) })
    expect(await old.panel.findByText('This browser cannot show notifications.')).toBeInTheDocument()
  })
})

describe('NotificationsSection rules', () => {
  it('saves what to show', async () => {
    const user = userEvent.setup()
    const { api, panel } = await renderSection({ [PATH]: answer(NONE), [`PUT ${PATH}`]: answer(NONE) })

    await user.click(await panel.findByRole('switch', { name: 'Hide the sender and the subject' }))
    await user.type(panel.getByRole('textbox', { name: 'Only from these senders' }), 'boss@example.com{Enter}@example.net')
    await user.click(panel.getByRole('switch', { name: 'Quiet hours' }))
    await user.click(panel.getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', PATH, {
      hideSubject: true,
      onlyFrom: ['boss@example.com', '@example.net'],
      quiet: { from: '22:00', to: '07:00', zone: 'Asia/Bangkok' },
    })
    await panel.findByText('Saved')
  })

  it('starts from what is saved, and turns quiet hours off', async () => {
    const user = userEvent.setup()
    const saved = { ...NONE, onlyFrom: ['a@example.com'], quiet: { from: '21:30', to: '06:00', zone: 'Asia/Bangkok' } }
    const { api, panel } = await renderSection({ [PATH]: answer(saved), [`PUT ${PATH}`]: answer(NONE) })
    expect(await panel.findByLabelText('From')).toHaveValue('21:30')
    expect(panel.getByRole('textbox', { name: 'Only from these senders' })).toHaveValue('a@example.com')

    await user.click(panel.getByRole('switch', { name: 'Quiet hours' }))
    await user.click(panel.getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', PATH, { hideSubject: false, onlyFrom: ['a@example.com'], quiet: null })
  })

  it('says what to fix before asking the API', async () => {
    const user = userEvent.setup()
    const { panel } = await renderSection({ [PATH]: answer({ ...NONE, quiet: { from: '07:00', to: '07:00', zone: 'UTC' } }) })
    const senders = await panel.findByRole('textbox', { name: 'Only from these senders' })
    expect(panel.getByText('Enter two different times.')).toBeInTheDocument()

    await user.type(senders, 'boss')
    expect(panel.getByText(/"boss" is not an address/)).toBeInTheDocument()
    await user.clear(senders)
    await user.click(senders)
    await user.paste(Array.from({ length: 51 }, (_, i) => `a${i}@example.com`).join('\n'))
    expect(panel.getByText('At most 50 senders.')).toBeInTheDocument()
    expect(panel.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('says why it could not save or load', async () => {
    const user = userEvent.setup()
    const failing = await renderSection({ [PATH]: answer(NONE), [`PUT ${PATH}`]: new ApiError(503, 'unavailable', 'down') })
    await user.click(await failing.panel.findByRole('switch', { name: 'Hide the sender and the subject' }))
    await user.click(failing.panel.getByRole('button', { name: 'Save' }))
    expect(await failing.panel.findByText(/not available/)).toBeInTheDocument()
    expect(failing.panel.queryByText('Saved')).not.toBeInTheDocument()
    document.body.replaceChildren()

    const { panel } = await renderSection({ [PATH]: new ApiError(503, 'unavailable', 'down') })
    expect(await panel.findByText(/not available/)).toBeInTheDocument()
  })
})

describe('NotificationsSection quiet hours', () => {
  it('can be saved again once the browser is in another time zone', async () => {
    fakePush()
    const quiet = { from: '22:00', to: '07:00', zone: 'Antarctica/Troll' }
    const { api, panel } = await renderSection({ [PATH]: answer({ ...NONE, quiet }), [`PUT ${PATH}`]: answer({ ...NONE, quiet }) })

    const save = await panel.findByRole('button', { name: 'Save' })
    expect(save).toBeEnabled()
    // Nothing was typed, so there is nothing to discard or to ask about on leaving.
    expect(panel.queryByRole('button', { name: 'Discard changes' })).not.toBeInTheDocument()
    await userEvent.click(save)

    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
    expect(api.send).toHaveBeenCalledWith('PUT', PATH, { hideSubject: false, onlyFrom: [], quiet: { from: '22:00', to: '07:00', zone } })
  })
})
