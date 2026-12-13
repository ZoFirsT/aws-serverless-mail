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
import { Navigation20Regular, Shield20Regular, SignOut20Regular } from '@fluentui/react-icons'
import { useMe } from '../api/queries'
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
  product: { fontWeight: tokens.fontWeightSemibold, flexGrow: 1 },
  account: { color: tokens.colorNeutralForeground1 },
})

interface TopBarProps {
  readonly navOpen: boolean
  readonly onToggleNav: () => void
  readonly onOpenSecurity: () => void
  readonly onSignOut: () => void
}

/** The dark, thin bar of a cloud console: menu, product name, account. */
export function TopBar({ navOpen, onToggleNav, onOpenSecurity, onSignOut }: TopBarProps) {
  const styles = useStyles()
  const me = useMe()
  const email = me.data?.email ?? ''
  return (
    <FluentProvider theme={headerTheme}>
      <header className={styles.bar}>
        <Button
          appearance="subtle"
          icon={<Navigation20Regular />}
          aria-label="Folders"
          aria-expanded={navOpen}
          onClick={onToggleNav}
        />
        <Text className={styles.product}>Serverless Mail</Text>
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
