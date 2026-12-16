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
  tokens,
} from '@fluentui/react-components'
import { DarkTheme20Regular, Keyboard20Regular, Navigation20Regular, Shield20Regular, Signature20Regular, SignOut20Regular } from '@fluentui/react-icons'
import { useMe } from '../api/queries'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { DEFAULT_FOLDER, formatRoute } from '../routes'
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
  product: { fontWeight: tokens.fontWeightSemibold, padding: `0 ${tokens.spacingHorizontalS}` },
  sections: { display: 'flex', gap: tokens.spacingHorizontalXS, flexGrow: 1 },
  current: { fontWeight: tokens.fontWeightSemibold, boxShadow: `inset 0 -2px 0 ${tokens.colorBrandStroke1}` },
  account: { color: tokens.colorNeutralForeground1 },
})

export type Section = 'mail' | 'admin'

const SECTIONS: readonly { readonly section: Section; readonly label: string; readonly href: string }[] = [
  { section: 'mail', label: 'Mail', href: formatRoute({ folder: DEFAULT_FOLDER }) },
  { section: 'admin', label: 'Admin', href: '/admin' },
]

interface TopBarProps {
  readonly section: Section
  /** Admins see the mail and admin sections; everyone else only has mail. */
  readonly canAdmin: boolean
  readonly navOpen: boolean
  readonly onToggleNav: () => void
  readonly onOpenSecurity: () => void
  readonly onOpenSignature: () => void
  readonly onSignOut: () => void
}

/** The dark, thin bar of a cloud console: menu, product name, account. */
export function TopBar({ section, canAdmin, navOpen, onToggleNav, onOpenSecurity, onOpenSignature, onSignOut }: TopBarProps) {
  const shortcutsOn = useShortcutsEnabled()
  const styles = useStyles()
  const me = useMe()
  const email = me.data?.email ?? ''
  return (
    <FluentProvider theme={headerTheme}>
      <header className={styles.bar}>
        {section === 'mail' && (
          <Button
            appearance="subtle"
            icon={<Navigation20Regular />}
            aria-label="Folders"
            aria-expanded={navOpen}
            onClick={onToggleNav}
          />
        )}
        <Text className={styles.product}>Serverless Mail</Text>
        {canAdmin ? (
          <nav className={styles.sections} aria-label="Sections">
            {SECTIONS.map((item) => (
              <Button
                key={item.section}
                as="a"
                appearance="subtle"
                href={item.href}
                aria-current={item.section === section ? 'page' : undefined}
                className={item.section === section ? styles.current : undefined}
                onClick={(event) => handleInAppClick(event, () => navigateTo(item.href))}
              >
                {item.label}
              </Button>
            ))}
          </nav>
        ) : (
          <span className={styles.sections} />
        )}
        <Menu positioning="below-end">
          <MenuTrigger disableButtonEnhancement>
            <Button
              appearance="subtle"
              className={styles.account}
              aria-label={email ? `Account: ${email}` : 'Account'}
              icon={<Avatar size={24} name={email || undefined} color="colorful" />}
            >
              {email}
            </Button>
          </MenuTrigger>
          <MenuPopover>
            <MenuList
              checkedValues={{ shortcuts: shortcutsOn ? ['on'] : [] }}
              onCheckedValueChange={(_, data) => data.name === 'shortcuts' && setShortcutsEnabled(data.checkedItems.includes('on'))}
            >
              {email && (
                <MenuItem icon={<Signature20Regular />} onClick={onOpenSignature}>
                  Signature
                </MenuItem>
              )}
              {email && (
                <MenuItem icon={<Shield20Regular />} onClick={onOpenSecurity}>
                  Security
                </MenuItem>
              )}
              <AppearanceMenu />
              <ShortcutsSwitch />
              <MenuItem icon={<SignOut20Regular />} onClick={onSignOut}>
                Sign out
              </MenuItem>
            </MenuList>
          </MenuPopover>
        </Menu>
      </header>
    </FluentProvider>
  )
}

const SCHEME_LABELS: readonly [ColorScheme, string][] = [
  ['system', 'Match system'],
  ['light', 'Light'],
  ['dark', 'Dark'],
]

/** Light, dark, or as the system is (#23). */
function AppearanceMenu() {
  const choice = useColorSchemeChoice()
  if (!choice) {
    return null
  }
  return (
    <Menu
      checkedValues={{ colorScheme: [choice.preference] }}
      onCheckedValueChange={(_, data) => {
        const next = SCHEME_LABELS.find(([value]) => value === data.checkedItems[0])
        if (next) {
          choice.setPreference(next[0])
        }
      }}
    >
      <MenuTrigger disableButtonEnhancement>
        <MenuItem icon={<DarkTheme20Regular />}>Appearance</MenuItem>
      </MenuTrigger>
      <MenuPopover>
        <MenuList>
          {SCHEME_LABELS.map(([value, label]) => (
            <MenuItemRadio key={value} name="colorScheme" value={value}>
              {label}
            </MenuItemRadio>
          ))}
        </MenuList>
      </MenuPopover>
    </Menu>
  )
}

/** The keyboard shortcuts, on or off (WCAG 2.1.4); checked by its menu list. */
function ShortcutsSwitch() {
  return (
    <MenuItemCheckbox name="shortcuts" value="on" icon={<Keyboard20Regular />}>
      Keyboard shortcuts
    </MenuItemCheckbox>
  )
}
