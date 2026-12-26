import {
  Avatar,
  Button,
  Menu,
  MenuDivider,
  MenuItem,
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
  ChevronDown16Regular,
  DarkTheme20Regular,
  LocalLanguage20Regular,
  Navigation20Regular,
  Settings20Regular,
  SignOut20Regular,
} from '@fluentui/react-icons'
import { useMe } from '../api/queries'
import { radius, size } from '../design/tokens'
import { FOLDERS_BUTTON_ID } from './foldersButton'
import { NARROW_MEDIA } from './useNarrow'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { useI18n } from '../i18n/useI18n'
import { Logo } from '../ui/Logo'
import { LANGUAGE_NAMES, SCHEMES, SCHEME_WORDS } from '../settings/preferences'
import { formatSettingsRoute } from '../settings/routes'
import { useColorSchemeChoice } from './useColorScheme'
import { useTopBarSlotRef } from './useTopBarSlot'

const useStyles = makeStyles({
  // White paper with a hairline, over the page's content.
  bar: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    boxSizing: 'border-box',
    height: size.topBar,
    padding: `0 ${tokens.spacingHorizontalL}`,
    backgroundColor: tokens.colorNeutralBackground1,
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    flexShrink: 0,
    [NARROW_MEDIA]: { gap: tokens.spacingHorizontalXS, padding: `0 ${tokens.spacingHorizontalS}` },
  },
  // The first to give way when the bar runs out of room.
  brand: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalS, minWidth: 0, padding: `0 ${tokens.spacingHorizontalXS}` },
  mark: { flexShrink: 0, display: 'flex' },
  product: {
    minWidth: 0,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
    fontSize: tokens.fontSizeBase400,
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: '-0.02em',
  },
  // Beside the sections a small phone has no room for the name, and half a name says less than the mark.
  productBesideSections: { '@media (max-width: 359px)': { display: 'none' } },
  sections: { display: 'flex', flexShrink: 0, gap: tokens.spacingHorizontalXXS },
  section: {
    display: 'inline-flex',
    alignItems: 'center',
    boxSizing: 'border-box',
    minHeight: '32px',
    padding: `0 ${tokens.spacingHorizontalM}`,
    borderRadius: radius.medium,
    color: tokens.colorNeutralForeground2,
    fontWeight: tokens.fontWeightMedium,
    textDecorationLine: 'none',
    whiteSpace: 'nowrap',
    ':hover': { color: tokens.colorNeutralForeground1, backgroundColor: tokens.colorSubtleBackgroundHover },
    ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}`, outlineOffset: '-2px' },
    [NARROW_MEDIA]: { padding: `0 ${tokens.spacingHorizontalS}` },
  },
  current: {
    color: tokens.colorBrandForeground2,
    backgroundColor: tokens.colorBrandBackground2,
    fontWeight: tokens.fontWeightSemibold,
    ':hover': { color: tokens.colorBrandForeground2, backgroundColor: tokens.colorBrandBackground2Hover },
  },
  // The page's own part of the bar (the mailbox's search), in the middle.
  slot: { flexGrow: 1, minWidth: 0, display: 'flex', justifyContent: 'center' },
  account: { flexShrink: 0, [NARROW_MEDIA]: { minWidth: 'auto' } },
  // On a phone the account menu's Settings is enough.
  gear: { flexShrink: 0, [NARROW_MEDIA]: { display: 'none' } },
  who: { padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalS}`, color: tokens.colorNeutralForeground3, overflowWrap: 'anywhere', maxWidth: '260px' },
  // On a phone the picture stands for it; the button's name still says it.
  email: { [NARROW_MEDIA]: { display: 'none' } },
})

export type Section = 'mail' | 'admin' | 'settings'

interface TopBarProps {
  readonly section: Section
  /** Admins see the mail and admin sections; everyone else only has mail. */
  readonly canAdmin: boolean
  /** Back to where the reader was in the mail. */
  readonly mailHref: string
  readonly navOpen: boolean
  readonly onToggleNav: () => void
  readonly onSignOut: () => void
}

/** The app's bar: menu, mark and product name, the sections, the page's search, settings, account. */
export function TopBar({ section, canAdmin, mailHref, navOpen, onToggleNav, onSignOut }: TopBarProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const slotRef = useTopBarSlotRef()
  const me = useMe()
  const email = me.data?.email ?? ''
  const sections = [
    { section: 'mail', label: t.shell.mail, href: mailHref },
    { section: 'admin', label: t.shell.admin, href: '/admin' },
  ] as const
  const openSettings = () => navigateTo(formatSettingsRoute())
  return (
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
      <div className={styles.brand}>
        <span className={styles.mark}>
          <Logo size={28} />
        </span>
        <Text className={mergeClasses(styles.product, canAdmin && styles.productBesideSections)}>{t.shell.product}</Text>
      </div>
      {canAdmin && (
        <nav className={styles.sections} aria-label={t.shell.sections}>
          {sections.map((item) => (
            <a
              key={item.section}
              href={item.href}
              aria-current={item.section === section ? 'page' : undefined}
              className={mergeClasses(styles.section, item.section === section && styles.current)}
              onClick={(event) => handleInAppClick(event, () => navigateTo(item.href))}
            >
              {item.label}
            </a>
          ))}
        </nav>
      )}
      <div ref={slotRef} className={styles.slot} />
      {email && (
        <Button
          as="a"
          className={styles.gear}
          href={formatSettingsRoute()}
          appearance={section === 'settings' ? 'secondary' : 'subtle'}
          icon={<Settings20Regular />}
          aria-label={t.settings.title}
          aria-current={section === 'settings' ? 'page' : undefined}
          onClick={(event) => handleInAppClick(event, openSettings)}
        />
      )}
      <Menu positioning="below-end">
        <MenuTrigger disableButtonEnhancement>
          <Button
            appearance="subtle"
            className={styles.account}
            aria-label={t.shell.account(email ?? '')}
            icon={<Avatar size={24} name={email || undefined} color="colorful" />}
          >
            <span className={styles.email}>{email}</span>
            <ChevronDown16Regular className={styles.email} aria-hidden />
          </Button>
        </MenuTrigger>
        <MenuPopover>
          <MenuList>
            {email && (
              <>
                <div className={styles.who} role="presentation">
                  {email}
                </div>
                <MenuItem icon={<Settings20Regular />} onClick={openSettings}>
                  {t.settings.title}
                </MenuItem>
              </>
            )}
            {/* Here as well as in the settings: a reader in the wrong language must find it at once. */}
            <AppearanceMenu />
            <LanguageMenu />
            <MenuDivider />
            <MenuItem icon={<SignOut20Regular />} onClick={onSignOut}>
              {t.shell.signOut}
            </MenuItem>
          </MenuList>
        </MenuPopover>
      </Menu>
    </header>
  )
}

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
