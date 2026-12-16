import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import { ApiProvider } from '../api/ApiContext'
import type { fakeApi } from '../test/fakes'
import { AdminPage } from './AdminPage'
import type { AdminRole } from './types'
import { I18nProvider } from '../i18n/I18n'

/** The signed-in admin in the admin tests. */
export const VIEWER_ID = 'viewer-1'

/** Renders the admin section at a path, for an admin of the given role. */
export function renderAdmin(path: string, role: AdminRole, api: ReturnType<typeof fakeApi>) {
  window.history.replaceState(null, '', path)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <I18nProvider>
      <FluentProvider theme={webLightTheme}>
        <QueryClientProvider client={queryClient}>
          <ApiProvider api={api}>
            <AdminPage role={role} userId={VIEWER_ID} />
          </ApiProvider>
        </QueryClientProvider>
      </FluentProvider>
    </I18nProvider>,
  )
  return api
}
