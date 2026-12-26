import {
  Breadcrumb,
  BreadcrumbButton,
  BreadcrumbDivider,
  BreadcrumbItem,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { navigateTo, usePathname } from '../navigation'
import { DomainDetail } from './DomainDetail'
import { DomainList } from './DomainList'
import { formatAdminRoute, parseAdminRoute } from './routes'
import type { AdminRole } from './types'
import { useI18n } from '../i18n/useI18n'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useUiStyles } from '../ui/styles'
import { GradientMesh } from '../ui/GradientMesh'

const useStyles = makeStyles({
  // The page scrolls as one; a band of the mesh washes its head.
  page: {
    position: 'relative',
    flexGrow: 1,
    minHeight: 0,
    overflowY: 'auto',
    overflowX: 'hidden',
    backgroundColor: tokens.colorNeutralBackground2,
  },
  band: {
    position: 'absolute',
    top: 0,
    left: 0,
    width: '100%',
    height: '200px',
    clipPath: 'polygon(0 0, 100% 0, 100% 66%, 0 100%)',
  },
  content: {
    position: 'relative',
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalXXL} ${tokens.spacingVerticalXXXL}`,
    [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalXXL}` },
  },
  // A long domain name is cut with an ellipsis, not run off the screen; the title under it has it whole.
  breadcrumb: {
    marginLeft: `calc(-1 * ${tokens.spacingHorizontalS})`,
    minWidth: 0,
    '& ol': { minWidth: 0 },
    '& li:last-child': { minWidth: 0, flexShrink: 1 },
    '& li:last-child > button': { display: 'block', minWidth: 0, maxWidth: '100%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  },
})

interface AdminPageProps {
  readonly role: AdminRole
  /** The signed-in admin, who may not change their own role or status. */
  readonly userId: string
}

/** Domain administration: the list of domains, then one domain's tabs, in a column of cards. */
export function AdminPage({ role, userId }: AdminPageProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const route = parseAdminRoute(usePathname())
  const isSuperAdmin = role === 'SUPER_ADMIN'
  const viewer = { userId, isSuperAdmin }

  return (
    <main className={styles.page}>
      <div className={styles.band}>
        <GradientMesh soft />
      </div>
      <div className={mergeClasses(ui.column, styles.content)}>
        <Breadcrumb className={styles.breadcrumb} aria-label={t.admin.location}>
          <BreadcrumbItem>
            <BreadcrumbButton current={route.domain === undefined} onClick={() => navigateTo(formatAdminRoute({ tab: 'overview' }))}>
              {t.admin.domains}
            </BreadcrumbButton>
          </BreadcrumbItem>
          {route.domain !== undefined && (
            <>
              <BreadcrumbDivider />
              <BreadcrumbItem>
                <BreadcrumbButton current>{route.domain}</BreadcrumbButton>
              </BreadcrumbItem>
            </>
          )}
        </Breadcrumb>
        <section aria-label={route.domain ?? t.admin.domains}>
          {route.domain === undefined ? (
            <DomainList isSuperAdmin={isSuperAdmin} />
          ) : (
            <DomainDetail key={route.domain} name={route.domain} tab={route.tab} viewer={viewer} />
          )}
        </section>
      </div>
    </main>
  )
}
