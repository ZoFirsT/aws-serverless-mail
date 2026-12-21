import { FluentProvider, MessageBar, MessageBarBody, Spinner, makeStyles } from '@fluentui/react-components'
import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { AdminPage } from './admin/AdminPage'
import { isAdminPath } from './admin/routes'
import { isAdmin } from './admin/types'
import { ApiProvider } from './api/ApiContext'
import { ApiError } from './api/client'
import { useMe } from './api/queries'
import { SignInPage } from './auth/SignInPage'
import type { Services } from './boot'
import { ErrorState } from './mail/ErrorState'
import { MailPage } from './mail/MailPage'
import { navigateTo, replaceWith, usePathname } from './navigation'
import { clearWhenLookedAt, forgetThisDevice, keepOnlyFor, onNotificationOpened } from './push'
import { DEFAULT_FOLDER, formatRoute } from './routes'
import { SecurityPanel } from './shell/SecurityPanel'
import { SenderNamePanel } from './shell/SenderNamePanel'
import { SignaturePanel } from './shell/SignaturePanel'
import { VacationPanel } from './shell/VacationPanel'
import { ForwardingPanel } from './shell/ForwardingPanel'
import { NotificationsPanel } from './shell/NotificationsPanel'
import { RecoveryPanel } from './shell/RecoveryPanel'
import { TopBar } from './shell/TopBar'
import { TopBarSlotProvider } from './shell/TopBarSlot'
import { useNarrow } from './shell/useNarrow'
import { componentStyles } from './design/componentStyles'
import { appDarkTheme, appTheme } from './design/theme'
import { ColorSchemeContext, useColorScheme } from './shell/useColorScheme'
import { I18nProvider } from './i18n/I18n'
import { useI18n } from './i18n/useI18n'

const useStyles = makeStyles({
  // dvh leaves out a phone browser's own bars; the first value is for browsers without it.
  app: { height: ['100vh', '100dvh'], display: 'flex', flexDirection: 'column' },
  center: { height: '100vh', display: 'grid', placeItems: 'center', padding: '16px' },
})

type State =
  | { readonly kind: 'starting' }
  /** No message: the app could not start, said in the chosen language. */
  | { readonly kind: 'failed'; readonly message?: string }
  | { readonly kind: 'signedOut'; readonly services: Services }
  | { readonly kind: 'signedIn'; readonly services: Services; readonly queryClient: QueryClient }

const STALE_MS = 30_000
const FORGET_DEVICE_MS = 2_000

/** A fresh cache per session, so one user's mail never shows for the next. */
function sessionClient(onUnauthorized: () => void): QueryClient {
  const onError = (error: Error) => {
    if (error instanceof ApiError && error.status === 401) {
      onUnauthorized()
    }
  }
  return new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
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
  const colorScheme = useColorScheme()
  const [state, setState] = useState<State>({ kind: 'starting' })
  const session = useRef<QueryClient | undefined>(undefined)
  const page = useRef<HTMLDivElement>(null)

  const signedOut = useCallback((services: Services) => setState({ kind: 'signedOut', services }), [])

  /** Drops the cached mail and the tokens, so a reload does not bring the session back. */
  const endSession = useCallback(
    async (services: Services) => {
      session.current?.clear()
      session.current = undefined
      try {
        await services.auth.signOut()
      } catch {
        // Revoking the refresh token failed (offline, say). Amplify has already
        // dropped the local tokens, and the next sign-in clears anything left.
      } finally {
        signedOut(services)
      }
    },
    [signedOut],
  )

  /** The user leaves, so this browser stops showing their mail. A session that only ran out keeps its notifications. */
  const signOut = async (services: Services) => {
    // It needs the session, so it goes first, but signing out neither waits long for it nor fails with it.
    const tooLong = new Promise<void>((resolve) => setTimeout(resolve, FORGET_DEVICE_MS))
    await Promise.race([forgetThisDevice(services.api).catch(() => undefined), tooLong])
    return endSession(services)
  }

  const signedIn = useCallback(
    (services: Services) => {
      const client: QueryClient = sessionClient(() => {
        // A late 401 from a session that has already ended must not end the next one.
        if (session.current === client) {
          void endSession(services)
        }
      })
      session.current = client
      setState({ kind: 'signedIn', services, queryClient: client })
    },
    [endSession],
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
          setState({ kind: 'failed', message: error instanceof Error ? error.message : undefined })
        }
      }
    }
    void start()
    return () => {
      cancelled = true
    }
  }, [boot, signedIn, signedOut])

  // An open dialog hides the page from screen readers. When the session ends
  // under one, Fluent's focus manager goes away with the mail app and never
  // shows the page again, so the sign-in page would stay hidden.
  useEffect(() => {
    if (state.kind === 'signedOut') {
      page.current?.closest('[aria-hidden="true"]')?.removeAttribute('aria-hidden')
    }
  }, [state.kind])

  return (
    <I18nProvider>
      <ColorSchemeContext.Provider value={colorScheme}>
        <FluentProvider ref={page} theme={colorScheme.dark ? appDarkTheme : appTheme} customStyleHooks_unstable={componentStyles}>
          {render()}
        </FluentProvider>
      </ColorSchemeContext.Provider>
    </I18nProvider>
  )

  function render() {
    switch (state.kind) {
      case 'starting':
        return <Busy label="starting" />
      case 'failed':
        return (
          <div className={styles.center} role="alert">
            <MessageBar intent="error">
              <MessageBarBody><CouldNotStart detail={state.message} /></MessageBarBody>
            </MessageBar>
          </div>
        )
      case 'signedOut':
        return <SignInPage auth={state.services.auth} recovery={state.services.recovery} onSignedIn={() => signedIn(state.services)} />
      case 'signedIn':
        return (
          <QueryClientProvider client={state.queryClient}>
            <ApiProvider api={state.services.api}>
              <TopBarSlotProvider>
                <SignedInApp services={state.services} onSignOut={() => void signOut(state.services)} />
              </TopBarSlotProvider>
            </ApiProvider>
          </QueryClientProvider>
        )
    }
  }
}

function SignedInApp({ services, onSignOut }: { services: Services; onSignOut: () => void }) {
  const styles = useStyles()
  const me = useMe()
  const narrow = useNarrow()
  // The folders start open where they fit beside the mail, and start over when the window changes between the two.
  const [navOpen, setNavOpen] = useState(!narrow)
  const [wasNarrow, setWasNarrow] = useState(narrow)
  if (narrow !== wasNarrow) {
    setWasNarrow(narrow)
    setNavOpen(!narrow)
  }
  const [securityOpen, setSecurityOpen] = useState(false)
  const [senderNameOpen, setSenderNameOpen] = useState(false)
  const [signatureOpen, setSignatureOpen] = useState(false)
  const [vacationOpen, setVacationOpen] = useState(false)
  const [forwardingOpen, setForwardingOpen] = useState(false)
  const [notificationsOpen, setNotificationsOpen] = useState(false)
  const [recoveryOpen, setRecoveryOpen] = useState(false)
  const canRecover = services.recovery !== undefined
  const role = me.data?.role
  const canAdmin = isAdmin(role)
  const wantsAdmin = isAdminPath(usePathname())
  // A user who opens an admin link gets the mailbox, and the URL says so.
  const sendToMail = wantsAdmin && me.isSuccess && !canAdmin

  useEffect(() => {
    if (sendToMail) {
      replaceWith(formatRoute({ folder: DEFAULT_FOLDER }))
    }
  }, [sendToMail])

  const userId = me.data?.userId
  useEffect(() => {
    if (userId) {
      // Failing leaves things as they were; the next start tries again.
      keepOnlyFor(userId).catch(() => undefined)
    }
  }, [userId])
  useEffect(() => onNotificationOpened(navigateTo), [])
  useEffect(clearWhenLookedAt, [])

  function section() {
    if (wantsAdmin && me.isPending) {
      return <Busy label="loading" />
    }
    if (wantsAdmin && me.isError) {
      return (
        <div className={styles.center}>
          <ErrorState error={me.error} onRetry={() => void me.refetch()} />
        </div>
      )
    }
    if (wantsAdmin && me.data && isAdmin(me.data.role)) {
      return <AdminPage role={me.data.role} userId={me.data.userId} />
    }
    return <MailPage navOpen={navOpen} navOverlay={narrow} onCloseNav={() => setNavOpen(false)} />
  }

  return (
    <div className={styles.app}>
      <TopBar
        section={wantsAdmin && canAdmin ? 'admin' : 'mail'}
        canAdmin={canAdmin}
        navOpen={navOpen}
        onToggleNav={() => setNavOpen((open) => !open)}
        onOpenSecurity={() => setSecurityOpen(true)}
        onOpenSenderName={() => setSenderNameOpen(true)}
        onOpenSignature={() => setSignatureOpen(true)}
        onOpenVacation={() => setVacationOpen(true)}
        onOpenForwarding={() => setForwardingOpen(true)}
        onOpenNotifications={() => setNotificationsOpen(true)}
        onOpenRecovery={canRecover ? () => setRecoveryOpen(true) : undefined}
        onSignOut={onSignOut}
      />
      {section()}
      {me.data && (
        <SecurityPanel auth={services.auth} email={me.data.email} open={securityOpen} onClose={() => setSecurityOpen(false)} />
      )}
      {me.data && <SenderNamePanel open={senderNameOpen} onClose={() => setSenderNameOpen(false)} />}
      {me.data && <SignaturePanel open={signatureOpen} onClose={() => setSignatureOpen(false)} />}
      {me.data && <VacationPanel open={vacationOpen} onClose={() => setVacationOpen(false)} />}
      {me.data && <ForwardingPanel open={forwardingOpen} onClose={() => setForwardingOpen(false)} />}
      {me.data && (
        <NotificationsPanel userId={me.data.userId} open={notificationsOpen} onClose={() => setNotificationsOpen(false)} />
      )}
      {me.data && canRecover && <RecoveryPanel open={recoveryOpen} onClose={() => setRecoveryOpen(false)} />}
    </div>
  )
}

/** A wait, said in the chosen language (inside the provider App renders). */
function Busy({ label }: { readonly label: 'starting' | 'loading' }) {
  const styles = useStyles()
  const { t } = useI18n()
  return <Spinner className={styles.center} label={t.app[label]} />
}

function CouldNotStart({ detail }: { readonly detail: string | undefined }) {
  const { t } = useI18n()
  return <>{detail ? `${t.app.couldNotStart} (${detail})` : t.app.couldNotStart}</>
}
