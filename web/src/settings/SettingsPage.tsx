import { makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { ArrowLeft16Regular } from '@fluentui/react-icons'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { AuthService } from '../auth/types'
import { size } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { handleInAppClick } from '../links'
import { navigateTo, replaceWith, setLeaveGuard } from '../navigation'
import { NARROW_MEDIA, useNarrow } from '../shell/useNarrow'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { useUiStyles } from '../ui/styles'
import { ForwardingSection } from './ForwardingSection'
import { NotificationsSection } from './NotificationsSection'
import { PreferencesCard } from './PreferencesCard'
import { RecoveryCard } from './RecoveryCard'
import { formatSettingsRoute, isSettingsPath, parseSettingsSection, type SettingsSection } from './routes'
import { SenderNameCard } from './SenderNameCard'
import { SettingsNav } from './SettingsNav'
import { SignatureCard } from './SignatureCard'
import { TwoStepCard } from './TwoStepCard'
import { type ReportUnsaved, UnsavedContext } from './unsaved'
import { useSettingStatuses } from './useSettingStatuses'
import { VacationCard } from './VacationCard'

const useStyles = makeStyles({
  page: { flexGrow: 1, minHeight: 0, overflowY: 'auto', overflowX: 'hidden', backgroundColor: tokens.colorNeutralBackground2 },
  layout: {
    display: 'grid',
    gridTemplateColumns: '260px minmax(0, 1fr)',
    gap: tokens.spacingHorizontalXXXL,
    alignItems: 'start',
    maxWidth: size.page,
    boxSizing: 'border-box',
    margin: '0 auto',
    padding: `${tokens.spacingVerticalXL} ${tokens.spacingHorizontalXXL} ${tokens.spacingVerticalXXXL}`,
    [NARROW_MEDIA]: {
      gridTemplateColumns: 'minmax(0, 1fr)',
      padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalXXL}`,
    },
  },
  // A column of cards no wider than a form reads well.
  content: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL, maxWidth: '640px', alignContent: 'start' },
  head: { display: 'grid', gap: tokens.spacingVerticalXXS },
  back: {
    display: 'inline-flex',
    justifySelf: 'start',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    minHeight: '32px',
    color: tokens.colorBrandForegroundLink,
    fontWeight: tokens.fontWeightMedium,
    textDecorationLine: 'none',
  },
  // Focus goes here to be read out; it is not a control, so it gets no ring.
  heading: { outlineStyle: 'none', ':focus-visible': { outlineStyle: 'none' } },
  about: { margin: 0, color: tokens.colorNeutralForeground3 },
})

interface SettingsPageProps {
  readonly auth: AuthService
  readonly email: string
  readonly userId: string
  /** The platform has password recovery. */
  readonly canRecover: boolean
  /** None at /settings: the list itself on a phone, the first section beside it elsewhere. */
  readonly section: SettingsSection | undefined
  readonly backHref: string
}

/** Every setting of the mailbox on one page: a list of sections, and the chosen one. */
export function SettingsPage({ auth, email, userId, canRecover, section, backHref }: SettingsPageProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const narrow = useNarrow()
  const statuses = useSettingStatuses(auth)
  const shown = sectionShown(section, narrow)
  const leaving = useLeaveGuard(shown, narrow)
  // A wide screen shows the first section at /settings, so the address says so: the
  // form then stays the same one if the window narrows, as when a tablet is turned.
  useEffect(() => {
    if (!narrow && section === undefined) {
      replaceWith(formatSettingsRoute('identity'))
    }
  }, [narrow, section])

  return (
    <main className={styles.page}>
      <div className={styles.layout}>
        {!(narrow && shown) && <SettingsNav current={shown} statuses={statuses} backHref={backHref} />}
        {shown && (
          <UnsavedContext.Provider value={leaving.report}>
            {/* A section of its own each time, so nothing typed in one shows in another. */}
            <section key={shown} className={styles.content} aria-labelledby="settings-heading">
              {narrow && (
                <a
                  className={styles.back}
                  href={formatSettingsRoute()}
                  onClick={(event) => handleInAppClick(event, () => navigateTo(formatSettingsRoute()))}
                >
                  <ArrowLeft16Regular aria-hidden />
                  {t.settings.title}
                </a>
              )}
              <div className={styles.head}>
                <Heading moveFocus={section !== undefined} className={mergeClasses(ui.display, styles.heading)}>
                  {t.settings.sections[shown]}
                </Heading>
                <p className={styles.about}>{t.settings.about[shown]}</p>
              </div>
              <Cards section={shown} auth={auth} email={email} userId={userId} canRecover={canRecover} />
            </section>
          </UnsavedContext.Provider>
        )}
      </div>
      <ConfirmDialog
        open={leaving.asking}
        title={t.settings.leave.title}
        confirmLabel={t.settings.leave.confirm}
        onCancel={leaving.stay}
        onConfirm={leaving.leave}
      >
        {t.settings.leave.body}
      </ConfirmDialog>
    </main>
  )
}

/** The section's title takes focus when the reader opens it, so it is read out and the keyboard starts there. */
function Heading({ moveFocus, className, children }: { readonly moveFocus: boolean; readonly className: string; readonly children: string }) {
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    if (moveFocus) {
      heading.current?.focus()
    }
  }, [moveFocus])
  return (
    <h1 ref={heading} id="settings-heading" tabIndex={-1} className={className}>
      {children}
    </h1>
  )
}

interface CardsProps extends Omit<SettingsPageProps, 'section' | 'backHref'> {
  readonly section: SettingsSection
}

function Cards({ section, auth, email, userId, canRecover }: CardsProps) {
  switch (section) {
    case 'identity':
      return (
        <>
          <SenderNameCard />
          <SignatureCard />
        </>
      )
    case 'vacation':
      return <VacationCard />
    case 'forwarding':
      return <ForwardingSection />
    case 'notifications':
      return <NotificationsSection userId={userId} />
    case 'security':
      return (
        <>
          <TwoStepCard auth={auth} email={email} />
          {canRecover && <RecoveryCard />}
        </>
      )
    case 'preferences':
      return <PreferencesCard />
  }
}

/** A narrow screen shows the list alone until a section is chosen; a wide one shows the first. */
function sectionShown(section: SettingsSection | undefined, narrow: boolean): SettingsSection | undefined {
  return section ?? (narrow ? undefined : 'identity')
}

/** While a form holds changes, moving on asks first; closing or reloading the tab asks too. */
function useLeaveGuard(shown: SettingsSection | undefined, narrow: boolean) {
  const [unsaved, setUnsaved] = useState<ReadonlySet<string>>(new Set())
  const [pending, setPending] = useState<(() => void) | undefined>()
  const report = useCallback<ReportUnsaved>((id, holds) => {
    setUnsaved((before) => {
      if (before.has(id) === holds) {
        return before
      }
      const next = new Set(before)
      if (holds) {
        next.add(id)
      } else {
        next.delete(id)
      }
      return next
    })
  }, [])
  const holds = unsaved.size > 0

  useEffect(() => {
    if (!holds) {
      return undefined
    }
    setLeaveGuard({
      // A link to the section already shown leaves its forms as they are.
      holds: (path) => path === undefined || !isSettingsPath(path) || sectionShown(parseSettingsSection(path), narrow) !== shown,
      ask: (go) => setPending(() => go),
    })
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => {
      setLeaveGuard(undefined)
      window.removeEventListener('beforeunload', warn)
    }
  }, [holds, shown, narrow])

  return {
    report,
    asking: pending !== undefined,
    stay: () => setPending(undefined),
    leave: () => {
      setPending(undefined)
      pending?.()
    },
  }
}
