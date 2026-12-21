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

const useStyles = makeStyles({
  page: {
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground2,
  },
  breadcrumb: { padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalXL}`, [NARROW_MEDIA]: { padding: `${tokens.spacingVerticalXS} ${tokens.spacingHorizontalS}` } },
  // One sheet on the canvas, which scrolls by itself.
  blade: {
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
    minHeight: 0,
    overflowY: 'auto',
    margin: `0 ${tokens.spacingHorizontalM} ${tokens.spacingVerticalM}`,
    [NARROW_MEDIA]: { margin: 0 },
  },
})

interface AdminPageProps {
  readonly role: AdminRole
  /** The signed-in admin, who may not change their own role or status. */
  readonly userId: string
}

/** Domain administration: the list of domains, then one domain's tabs, in a single blade. */
export function AdminPage({ role, userId }: AdminPageProps) {
  const { t } = useI18n()
  const styles = useStyles()
  const ui = useUiStyles()
  const route = parseAdminRoute(usePathname())
  const isSuperAdmin = role === 'SUPER_ADMIN'
  const viewer = { userId, isSuperAdmin }

  return (
    <main className={styles.page}>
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
      <section className={mergeClasses(ui.surface, styles.blade)} aria-label={route.domain ?? t.admin.domains}>
        {route.domain === undefined ? (
          <DomainList isSuperAdmin={isSuperAdmin} />
        ) : (
          <DomainDetail key={route.domain} name={route.domain} tab={route.tab} viewer={viewer} />
        )}
      </section>
    </main>
  )
}
