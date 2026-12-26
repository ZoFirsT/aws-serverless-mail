import { makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import {
  Alert20Regular,
  ArrowLeft16Regular,
  CalendarArrowRight20Regular,
  ChevronRight16Regular,
  DarkTheme20Regular,
  MailArrowForward20Regular,
  PersonEdit20Regular,
  Shield20Regular,
} from '@fluentui/react-icons'
import type { ReactElement } from 'react'
import { radius } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { formatSettingsRoute, type SettingsSection } from './routes'
import type { SettingStatuses } from './useSettingStatuses'

const ICONS: Readonly<Record<SettingsSection, ReactElement>> = {
  identity: <PersonEdit20Regular />,
  vacation: <CalendarArrowRight20Regular />,
  forwarding: <MailArrowForward20Regular />,
  notifications: <Alert20Regular />,
  security: <Shield20Regular />,
  preferences: <DarkTheme20Regular />,
}

const GROUPS: readonly { readonly group: 'mail' | 'account' | 'app'; readonly sections: readonly SettingsSection[] }[] = [
  { group: 'mail', sections: ['identity', 'vacation', 'forwarding', 'notifications'] },
  { group: 'account', sections: ['security'] },
  { group: 'app', sections: ['preferences'] },
]

const useStyles = makeStyles({
  nav: { display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: tokens.spacingVerticalL, alignContent: 'start' },
  back: {
    display: 'inline-flex',
    justifySelf: 'start',
    alignItems: 'center',
    gap: tokens.spacingHorizontalXS,
    minHeight: '32px',
    color: tokens.colorBrandForegroundLink,
    fontWeight: tokens.fontWeightMedium,
    textDecorationLine: 'none',
    ':hover': { textDecorationLine: 'underline' },
  },
  group: { display: 'grid', gap: tokens.spacingVerticalXXS },
  groupName: {
    margin: 0,
    padding: `0 ${tokens.spacingHorizontalM}`,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground3,
  },
  list: { display: 'grid', gap: tokens.spacingVerticalXXS, listStyleType: 'none', margin: 0, padding: 0 },
  // On a phone the list is the page, on a card of its own.
  narrowList: {
    [NARROW_MEDIA]: {
      backgroundColor: tokens.colorNeutralBackground1,
      border: `1px solid ${tokens.colorNeutralStroke2}`,
      borderRadius: radius.surface,
      overflow: 'hidden',
    },
  },
  item: {
    display: 'grid',
    gridTemplateColumns: 'auto minmax(0, 1fr) auto',
    alignItems: 'center',
    columnGap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalM}`,
    borderRadius: radius.medium,
    color: tokens.colorNeutralForeground1,
    textDecorationLine: 'none',
    ':hover': { backgroundColor: tokens.colorSubtleBackgroundHover },
    ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}`, outlineOffset: '-2px' },
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalM}`, borderRadius: 0 },
  },
  current: {
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground2,
    ':hover': { backgroundColor: tokens.colorBrandBackground2Hover },
  },
  icon: { display: 'flex' },
  name: { display: 'block', fontWeight: tokens.fontWeightSemibold },
  status: {
    display: 'block',
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground3,
  },
  attention: { color: tokens.colorStatusWarningForeground1, fontWeight: tokens.fontWeightSemibold },
  chevron: { color: tokens.colorNeutralForeground3 },
})

interface SettingsNavProps {
  readonly current: SettingsSection | undefined
  readonly statuses: SettingStatuses
  /** Where the reader came from in the mail. */
  readonly backHref: string
}

/** The sections of the settings, each with what it is set to now. */
export function SettingsNav({ current, statuses, backHref }: SettingsNavProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const words = t.settings
  return (
    <nav className={styles.nav} aria-label={words.title}>
      <a className={styles.back} href={backHref} onClick={(event) => handleInAppClick(event, () => navigateTo(backHref))}>
        <ArrowLeft16Regular aria-hidden />
        {words.backToMail}
      </a>
      {GROUPS.map(({ group, sections }) => (
        <div key={group} className={styles.group}>
          <p className={styles.groupName} id={`settings-group-${group}`}>
            {words.groups[group]}
          </p>
          <ul className={mergeClasses(styles.list, styles.narrowList)} aria-labelledby={`settings-group-${group}`}>
            {sections.map((section) => (
              <li key={section}>
                <NavItem section={section} current={current} status={statuses[section]} />
              </li>
            ))}
          </ul>
        </div>
      ))}
    </nav>
  )
}

interface NavItemProps {
  readonly section: SettingsSection
  readonly current: SettingsSection | undefined
  readonly status: SettingStatuses[SettingsSection]
}

function NavItem({ section, current, status }: NavItemProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const href = formatSettingsRoute(section)
  const nameId = `settings-nav-${section}`
  const statusId = `${nameId}-status`
  return (
    <a
      className={mergeClasses(styles.item, section === current && styles.current)}
      href={href}
      aria-current={section === current ? 'page' : undefined}
      // The name is the section's; what it is set to is read after it.
      aria-labelledby={nameId}
      aria-describedby={status ? statusId : undefined}
      onClick={(event) => handleInAppClick(event, () => navigateTo(href))}
    >
      <span className={styles.icon} aria-hidden>
        {ICONS[section]}
      </span>
      <span>
        <span className={styles.name} id={nameId}>
          {t.settings.sections[section]}
        </span>
        {status && (
          <span className={mergeClasses(styles.status, status.attention && styles.attention)} id={statusId}>
            {status.text}
          </span>
        )}
      </span>
      <ChevronRight16Regular className={styles.chevron} aria-hidden />
    </a>
  )
}
