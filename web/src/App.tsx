import { FluentProvider, MessageBar, MessageBarBody, Spinner, makeStyles } from '@fluentui/react-components'
import { QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useCallback, useEffect, useState } from 'react'
import { ApiProvider } from './api/ApiContext'
import { ApiError } from './api/client'
import { SignInPage } from './auth/SignInPage'
import type { Services } from './boot'
import { MailPage } from './mail/MailPage'
import { TopBar } from './shell/TopBar'
import { appTheme } from './theme'

const useStyles = makeStyles({
  app: { height: '100vh', display: 'flex', flexDirection: 'column' },
  center: { height: '100vh', display: 'grid', placeItems: 'center', padding: '16px' },
})

type State =
  | { readonly kind: 'starting' }
  | { readonly kind: 'failed'; readonly message: string }
  | { readonly kind: 'signedOut'; readonly services: Services }
  | { readonly kind: 'signedIn'; readonly services: Services; readonly queryClient: QueryClient }

const STALE_MS = 30_000

/** A fresh cache per session, so one user's mail never shows for the next. */
function sessionClient(onUnauthorized: () => void): QueryClient {
  return new QueryClient({
    queryCache: new QueryCache({
      onError: (error) => {
        if (error instanceof ApiError && error.status === 401) {
          onUnauthorized()
        }
      },
    }),
    defaultOptions: {
      queries: {
        staleTime: STALE_MS,
        retry: (count, error) => !(error instanceof ApiError && error.status < 500 && error.status > 0) && count < 2,
      },
    },
  })
}

export default function App({ boot }: { boot: () => Promise<Services> }) {
  const styles = useStyles()
  const [state, setState] = useState<State>({ kind: 'starting' })

  const signedOut = useCallback((services: Services) => setState({ kind: 'signedOut', services }), [])
  const signedIn = useCallback(
    (services: Services) =>
      setState({ kind: 'signedIn', services, queryClient: sessionClient(() => signedOut(services)) }),
    [signedOut],
  )

  useEffect(() => {
    let cancelled = false
    async function start(): Promise<void> {
      try {
        const services = await boot()
        const active = await services.auth.isSignedIn()
        if (!cancelled) {
          if (active) {
            signedIn(services)
          } else {
            signedOut(services)
          }
        }
      } catch (error) {
        if (!cancelled) {
          setState({ kind: 'failed', message: error instanceof Error ? error.message : 'The app could not start.' })
        }
      }
    }
    void start()
    return () => {
      cancelled = true
    }
  }, [boot, signedIn, signedOut])

  async function signOut(services: Services): Promise<void> {
    try {
      await services.auth.signOut()
    } finally {
      signedOut(services)
    }
  }

  return <FluentProvider theme={appTheme}>{render()}</FluentProvider>

  function render() {
    switch (state.kind) {
      case 'starting':
        return <Spinner className={styles.center} label="Starting" />
      case 'failed':
        return (
          <div className={styles.center} role="alert">
            <MessageBar intent="error">
              <MessageBarBody>{state.message}</MessageBarBody>
            </MessageBar>
          </div>
        )
      case 'signedOut':
        return <SignInPage auth={state.services.auth} onSignedIn={() => signedIn(state.services)} />
      case 'signedIn':
        return (
          <QueryClientProvider client={state.queryClient}>
            <ApiProvider api={state.services.api}>
              <SignedInApp onSignOut={() => void signOut(state.services)} />
            </ApiProvider>
          </QueryClientProvider>
        )
    }
  }
}

function SignedInApp({ onSignOut }: { onSignOut: () => void }) {
  const styles = useStyles()
  const [navOpen, setNavOpen] = useState(true)
  return (
    <div className={styles.app}>
      <TopBar onToggleNav={() => setNavOpen((open) => !open)} onSignOut={onSignOut} />
      <MailPage navOpen={navOpen} />
    </div>
  )
}
