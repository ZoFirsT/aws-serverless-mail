import {
  Avatar,
  Button,
  FluentProvider,
  Menu,
  MenuItem,
  MenuItemCheckbox,
  MenuItemRadio,
  MenuList,
  MenuPopover,
  MenuTrigger,
  Text,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import {
  Alert20Regular,
  CalendarArrowRight20Regular,
  DarkTheme20Regular,
  Keyboard20Regular,
  LocalLanguage20Regular,
  KeyReset20Regular,
  MailArrowForward20Regular,
  Navigation20Regular,
  Shield20Regular,
  PersonEdit20Regular,
  Signature20Regular,
  SignOut20Regular,
} from '@fluentui/react-icons'
import { useMe } from '../api/queries'
import { ACCOUNT_BUTTON_ID } from './accountMenu'
import { FOLDERS_BUTTON_ID } from './foldersButton'
import { NARROW_MEDIA } from './useNarrow'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { DEFAULT_FOLDER, formatRoute } from '../routes'
import { useI18n } from '../i18n/useI18n'
import type { Language } from '../i18n/messages'
import { headerTheme } from '../theme'
import { type ColorScheme, useColorSchemeChoice } from './useColorScheme'
import { setShortcutsEnabled, useShortcutsEnabled } from './useShortcutsEnabled'

const useStyles = makeStyles({
  bar: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalS,
    height: '40px',
    padding: `0 ${tokens.spacingHorizontalS}`,
    backgroundColor: tokens.colorNeutralBackground1,
    flexShrink: 0,
  },
  // The first to give way when the bar runs out of room.
  product: {
    minWidth: 0,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
    fontWeight: tokens.fontWeightSemibold,
    padding: `0 ${tokens.spacingHorizontalS}`,
  },
  sections: { display: 'flex', flexShrink: 0, gap: tokens.spacingHorizontalXS, flexGrow: 1 },
  section: { [NARROW_MEDIA]: { minWidth: 'auto' } },
  current: { fontWeight: tokens.fontWeightSemibold, boxShadow: `inset 0 -2px 0 ${tokens.colorBrandStroke1}` },
  account: { flexShrink: 0, color: tokens.colorNeutralForeground1, [NARROW_MEDIA]: { minWidth: 'auto' } },
  // On a phone the picture stands for it; the button's name still says it.
  email: { [NARROW_MEDIA]: { display: 'none' } },
})

export type Section = 'mail' | 'admin'

const SECTIONS: readonly { readonly section: Section; readonly label: 'mail' | 'admin'; readonly href: string }[] = [
  { section: 'mail', label: 'mail', href: formatRoute({ folder: DEFAULT_FOLDER }) },
  { section: 'admin', label: 'admin', href: '/admin' },
]

interface TopBarProps {
  readonly section: Section
  /** Admins see the mail and admin sections; everyone else only has mail. */
  readonly canAdmin: boolean
  readonly navOpen: boolean
  readonly onToggleNav: () => void
  readonly onOpenSecurity: () => void
  readonly onOpenSenderName: () => void
  readonly onOpenSignature: () => void
  readonly onOpenVacation: () => void
  readonly onOpenForwarding: () => void
  readonly onOpenNotifications: () => void
  /** Unset where the platform has no password recovery. */
  readonly onOpenRecovery: (() => void) | undefined
  readonly onSignOut: () => void
}

/** The dark, thin bar of a cloud console: menu, product name, account. */
export function TopBar({
  section,
  canAdmin,
  navOpen,
  onToggleNav,
  onOpenSecurity,
  onOpenSenderName,
  onOpenSignature,
  onOpenVacation,
  onOpenForwarding,
  onOpenNotifications,
  onOpenRecovery,
  onSignOut,
}: TopBarProps) {
  const shortcutsOn = useShortcutsEnabled()
  const { t } = useI18n()
  const styles = useStyles()
  const me = useMe()
  const email = me.data?.email ?? ''
  return (
    <FluentProvider theme={headerTheme}>
      <header className={styles.bar}>
        {section === 'mail' && (
          <Button
            appearance="subtle"
            id={FOLDERS_BUTTON_ID}
            icon={<Navigation20Regular />}
            aria-label={t.shell.folders}
            aria-expanded={navOpen}
            onClick={onToggleNav}
          />
        )}
        <Text className={styles.product}>{t.shell.product}</Text>
        {canAdmin ? (
          <nav className={styles.sections} aria-label={t.shell.sections}>
            {SECTIONS.map((item) => (
              <Button
                key={item.section}
                as="a"
                appearance="subtle"
                href={item.href}
                aria-current={item.section === section ? 'page' : undefined}
                className={mergeClasses(styles.section, item.section === section && styles.current)}
                onClick={(event) => handleInAppClick(event, () => navigateTo(item.href))}
              >
                {t.shell[item.label]}
              </Button>
            ))}
          </nav>
        ) : (
          <span className={styles.sections} />
        )}
        <Menu positioning="below-end">
          <MenuTrigger disableButtonEnhancement>
            <Button
              id={ACCOUNT_BUTTON_ID}
              appearance="subtle"
              className={styles.account}
              aria-label={t.shell.account(email ?? '')}
              icon={<Avatar size={24} name={email || undefined} color="colorful" />}
            >
              <span className={styles.email}>{email}</span>
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList
              checkedValues={{ shortcuts: shortcutsOn ? ['on'] : [] }}
              onCheckedValueChange={(_, data) => data.name === 'shortcuts' && setShortcutsEnabled(data.checkedItems.includes('on'))}
            >
              {email && (
                <MenuItem icon={<PersonEdit20Regular />} onClick={onOpenSenderName}>
                  {t.senderName.title}
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<Signature20Regular />} onClick={onOpenSignature}>
                  {t.shell.signature}
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<CalendarArrowRight20Regular />} onClick={onOpenVacation}>
                  {t.vacation.menu}
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<MailArrowForward20Regular />} onClick={onOpenForwarding}>
                  {t.forwarding.menu}
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<Alert20Regular />} onClick={onOpenNotifications}>
                  {t.notifications.title}
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<Shield20Regular />} onClick={onOpenSecurity}>
                  {t.shell.security}
                </MenuItem>
              )}
              {email && onOpenRecovery && (
                <MenuItem icon={<KeyReset20Regular />} onClick={onOpenRecovery}>
                  {t.recovery.menu}
                </MenuItem>
              )}
              <AppearanceMenu />
              <LanguageMenu />
              <ShortcutsSwitch />
              <MenuItem icon={<SignOut20Regular />} onClick={onSignOut}>
                {t.shell.signOut}
              </MenuItem>
            </MenuList>
          </MenuPopover>
        </Menu>
      </header>
    </FluentProvider>
  )
}

const SCHEMES: readonly ColorScheme[] = ['system', 'light', 'dark']
const SCHEME_WORDS = { system: 'matchSystem', light: 'light', dark: 'dark' } as const

/** Light, dark, or as the system is (#23). */
function AppearanceMenu() {
  const choice = useColorSchemeChoice()
  const { t } = useI18n()
  if (!choice) {
    return null
  }
  return (
    <Menu
      checkedValues={{ colorScheme: [choice.preference] }}
      onCheckedValueChange={(_, data) => {
        const next = SCHEMES.find((value) => value === data.checkedItems[0])
        if (next) {
          choice.setPreference(next)
        }
      }}
    >
      <MenuTrigger disableButtonEnhancement>
        <MenuItem icon={<DarkTheme20Regular />}>{t.shell.appearance}</MenuItem>
      </MenuTrigger>
      <MenuPopover>
        <MenuList>
          {SCHEMES.map((value) => (
            <MenuItemRadio key={value} name="colorScheme" value={value}>
              {t.shell[SCHEME_WORDS[value]]}
            </MenuItemRadio>
          ))}
        </MenuList>
      </MenuPopover>
    </Menu>
  )
}

/** The keyboard shortcuts, on or off (WCAG 2.1.4); checked by its menu list. */
function ShortcutsSwitch() {
  const { t } = useI18n()
  return (
    <MenuItemCheckbox name="shortcuts" value="on" icon={<Keyboard20Regular />}>
      {t.shell.keyboardShortcuts}
    </MenuItemCheckbox>
  )
}

/** Each language named in itself, so either reader finds theirs. */
const LANGUAGE_NAMES: readonly [Language, string][] = [
  ['th', 'ไทย'],
  ['en', 'English'],
]

/** Thai or English (#23). */
function LanguageMenu() {
  const { t, lang, setLang } = useI18n()
  return (
    <Menu
      checkedValues={{ language: [lang] }}
      onCheckedValueChange={(_, data) => {
        const next = LANGUAGE_NAMES.find(([value]) => value === data.checkedItems[0])
        if (next) {
          setLang(next[0])
        }
      }}
    >
      <MenuTrigger disableButtonEnhancement>
        <MenuItem icon={<LocalLanguage20Regular />}>{t.shell.language}</MenuItem>
      </MenuTrigger>
      <MenuPopover>
        <MenuList>
          {LANGUAGE_NAMES.map(([value, name]) => (
            <MenuItemRadio key={value} name="language" value={value} lang={value}>
              {name}
            </MenuItemRadio>
          ))}
        </MenuList>
      </MenuPopover>
    </Menu>
  )
}
