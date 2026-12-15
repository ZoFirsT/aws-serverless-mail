import {
  Avatar,
  Button,
  FluentProvider,
  Menu,
  MenuItem,
  MenuList,
  MenuPopover,
  MenuTrigger,
  Text,
  makeStyles,
  tokens,
} from '@fluentui/react-components'
import { Navigation20Regular, Shield20Regular, Signature20Regular, SignOut20Regular } from '@fluentui/react-icons'
import { useMe } from '../api/queries'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { DEFAULT_FOLDER, formatRoute } from '../routes'
import { headerTheme } from '../theme'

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
            <MenuList>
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
