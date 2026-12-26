import { makeStyles, tokens } from '@fluentui/react-components'
import { ArrowForward24Regular, ChevronRight20Regular, Globe24Regular, People24Regular } from '@fluentui/react-icons'
import type { ReactElement } from 'react'
import { radius } from '../design/tokens'
import { useI18n } from '../i18n/useI18n'
import { handleInAppClick } from '../links'
import { navigateTo } from '../navigation'
import { formatAdminRoute } from './routes'
import type { DomainSummary } from './types'

const useStyles = makeStyles({
  list: {
    display: 'grid',
    gridTemplateColumns: 'repeat(auto-fit, minmax(min(260px, 100%), 1fr))',
    gap: tokens.spacingVerticalM,
    listStyleType: 'none',
    margin: 0,
    padding: 0,
  },
  card: {
    display: 'grid',
    gridTemplateColumns: 'auto minmax(0, 1fr) auto',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    height: '100%',
    boxSizing: 'border-box',
    padding: tokens.spacingHorizontalL,
    color: tokens.colorNeutralForeground1,
    textDecorationLine: 'none',
    backgroundColor: tokens.colorNeutralBackground1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: radius.surface,
    boxShadow: tokens.shadow4,
    transitionProperty: 'border-color, box-shadow',
    transitionDuration: tokens.durationFast,
    ':hover': { borderTopColor: tokens.colorBrandStroke1, borderRightColor: tokens.colorBrandStroke1, borderBottomColor: tokens.colorBrandStroke1, borderLeftColor: tokens.colorBrandStroke1, boxShadow: tokens.shadow8 },
    ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}`, outlineOffset: '2px' },
  },
  icon: {
    display: 'flex',
    padding: tokens.spacingHorizontalS,
    borderRadius: radius.medium,
    color: tokens.colorBrandForeground2,
    backgroundColor: tokens.colorBrandBackground2,
  },
  name: { display: 'block', fontSize: tokens.fontSizeBase400, fontWeight: tokens.fontWeightSemibold },
  about: { display: 'block', fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3 },
  chevron: { color: tokens.colorNeutralForeground3 },
})

interface Shortcut {
  readonly tab: 'users' | 'aliases' | 'dns'
  readonly icon: ReactElement
}

/** An alias domain has no mailboxes or aliases of its own: only its records are worth a way in. */
const SHORTCUTS: readonly Shortcut[] = [
  { tab: 'users', icon: <People24Regular /> },
  { tab: 'aliases', icon: <ArrowForward24Regular /> },
  { tab: 'dns', icon: <Globe24Regular /> },
]

/** The everyday places of a domain, a click away from its overview. */
export function DomainShortcuts({ domain }: { readonly domain: DomainSummary }) {
  const { t } = useI18n()
  const styles = useStyles()
  const shown = domain.aliasOf ? SHORTCUTS.filter(({ tab }) => tab === 'dns') : SHORTCUTS
  return (
    <ul className={styles.list}>
      {shown.map(({ tab, icon }) => {
        const href = formatAdminRoute({ domain: domain.name, tab })
        return (
          <li key={tab}>
            <a
              className={styles.card}
              href={href}
              aria-labelledby={`domain-shortcut-${tab}`}
              aria-describedby={`domain-shortcut-${tab}-about`}
              onClick={(event) => handleInAppClick(event, () => navigateTo(href))}
            >
              <span className={styles.icon} aria-hidden>
                {icon}
              </span>
              <span>
                <span className={styles.name} id={`domain-shortcut-${tab}`}>
                  {t.admin.tabs[tab]}
                </span>
                <span className={styles.about} id={`domain-shortcut-${tab}-about`}>
                  {t.admin.shortcuts[tab]}
                </span>
              </span>
              <ChevronRight20Regular className={styles.chevron} aria-hidden />
            </a>
          </li>
        )
      })}
    </ul>
  )
}
