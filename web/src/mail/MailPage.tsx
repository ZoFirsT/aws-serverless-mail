import {
  Body1,
  Breadcrumb,
  Button,
  BreadcrumbButton,
  BreadcrumbDivider,
  BreadcrumbItem,
  Subtitle1,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { Compose20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { useFolders, useMe } from '../api/queries'
import { ComposeProvider, useCompose } from '../compose/ComposeContext'
import { newDraft } from '../compose/draft'
import { DEFAULT_FOLDER } from '../routes'
import { useRoute } from '../useRoute'
import { FolderNav } from './FolderNav'
import { FolderSearch, SearchResults } from './MailSearch'
import { focusMessageList } from './listFocus'
import { MessageView } from './MessageView'
import { ShortcutsDialog } from './ShortcutsDialog'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useShortcutsEnabled } from '../shell/useShortcutsEnabled'
import { useShortcuts } from './useShortcuts'
import { useChangeSync } from './useChangeSync'
import { FolderMessages } from './FolderMessages'
import { folderLabel, useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  // Clipped sideways, so nothing too wide can slide the whole page (#114).
  page: { display: 'flex', flexGrow: 1, minHeight: 0, overflowX: 'clip' },
  content: { display: 'flex', flexDirection: 'column', flexGrow: 1, minWidth: 0, backgroundColor: tokens.colorNeutralBackground2 },
  topRow: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM, paddingRight: tokens.spacingHorizontalL },
  newMessage: { flexShrink: 0, whiteSpace: 'nowrap' },
  breadcrumb: { minWidth: 0, padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalL}`, flexGrow: 1 },
  blades: { display: 'flex', flexGrow: 1, minHeight: 0, gap: tokens.spacingHorizontalS, padding: `0 ${tokens.spacingHorizontalS} ${tokens.spacingVerticalS}` },
  blade: {
    display: 'flex',
    flexDirection: 'column',
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: tokens.shadow4,
  },
  listBlade: { width: '380px', flexShrink: 0, [NARROW_MEDIA]: { width: '100%' } },
  readBlade: { flexGrow: 1, minWidth: 0 },
  hiddenOnNarrow: { [NARROW_MEDIA]: { display: 'none' } },
  bladeTitle: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}`, borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  empty: { padding: tokens.spacingHorizontalL, color: tokens.colorNeutralForeground3 },
})

interface MailProps {
  readonly navOpen: boolean
  /** Whether the folders open over the mail, on a narrow screen, not beside it. */
  readonly navOverlay: boolean
  readonly onCloseNav: () => void
}

/** The mailbox, with a message being written over it when the user writes one. */
export function MailPage({ navOpen = true, navOverlay = false, onCloseNav = () => {} }: Partial<MailProps>) {
  return (
    <ComposeProvider>
      <Mail navOpen={navOpen} navOverlay={navOverlay} onCloseNav={onCloseNav} />
    </ComposeProvider>
  )
}

function NewMessageButton() {
  const styles = useStyles()
  const compose = useCompose()
  // The message is sent from the user's own address, known once /api/me answers.
  const me = useMe()
  const { t } = useI18n()
  return (
    <Button
      className={styles.newMessage}
      appearance="primary"
      icon={<Compose20Regular />}
      disabled={!me.data}
      onClick={() => compose(newDraft())}
    >
      {t.mail.newMessage}
    </Button>
  )
}

/** Portal-style layout: folder navigation, then the list and the reading pane as side-by-side blades. */
function Mail({ navOpen, navOverlay, onCloseNav }: MailProps) {
  const styles = useStyles()
  const [route, navigate] = useRoute()
  const folders = useFolders()
  useChangeSync()
  const { t } = useI18n()
  const current = folders.data?.find((f) => f.id === route.folder)
  const folderName = current ? folderLabel(t, current) : route.folder
  const compose = useCompose()
  const me = useMe()
  const [helpOpen, setHelpOpen] = useState(false)
  const shortcutsOn = useShortcutsEnabled()
  useShortcuts({
    search: () => document.querySelector<HTMLInputElement>('[role="search"] input')?.focus(),
    compose: () => me.data && compose(newDraft()),
    goTo: (folder) => navigate({ folder }),
    help: () => setHelpOpen(true),
  }, shortcutsOn)

  return (
    <div className={styles.page}>
      <FolderNav
        open={navOpen}
        overlay={navOverlay}
        selected={route.folder}
        onSelect={(folder) => navigate({ folder })}
        onClose={onCloseNav}
      />
      <main className={styles.content}>
        <div className={styles.topRow}>
          <Breadcrumb className={styles.breadcrumb} aria-label={t.mail.location}>
            <BreadcrumbItem>
              <BreadcrumbButton onClick={() => navigate({ folder: DEFAULT_FOLDER })}>{t.shell.mail}</BreadcrumbButton>
            </BreadcrumbItem>
            <BreadcrumbDivider />
            <BreadcrumbItem>
              <BreadcrumbButton current>{folderName}</BreadcrumbButton>
            </BreadcrumbItem>
          </Breadcrumb>
          <NewMessageButton />
        </div>
        <div className={styles.blades}>
          <section
            aria-label={folderName}
            className={mergeClasses(styles.blade, styles.listBlade, route.uid !== undefined && styles.hiddenOnNarrow)}
          >
            <Subtitle1 as="h1" className={styles.bladeTitle}>
              {route.query ? t.search.title(folderName) : folderName}
            </Subtitle1>
            {/* Keyed by folder so each starts afresh; the prefixes keep sibling keys apart. */}
            <FolderSearch
              key={`search:${route.folder}`}
              folderName={folderName}
              query={route.query}
              onSearch={(query) => navigate(query ? { folder: route.folder, query } : { folder: route.folder })}
            />
            {route.query ? (
              <SearchResults
                key={`results:${route.folder}?${route.query}`}
                folder={route.folder}
                folderName={folderName}
                query={route.query}
                selectedUid={route.uid}
                onOpen={(uid) => navigate({ folder: route.folder, uid, query: route.query })}
              />
            ) : (
              <FolderMessages
                key={`list:${route.folder}`}
                folder={route.folder}
                label={t.mail.messagesIn(folderName)}
                selectedUid={route.uid}
                onOpen={(uid) => navigate({ folder: route.folder, uid })}
                onOpenLeft={() => navigate({ folder: route.folder })}
              />
            )}
          </section>
          <div className={mergeClasses(styles.blade, styles.readBlade, route.uid === undefined && styles.hiddenOnNarrow)}>
            {route.uid === undefined ? (
              <Body1 className={styles.empty}>{t.mail.selectMessage}</Body1>
            ) : (
              <MessageView
                key={`${route.folder}/${route.uid}`}
                folder={route.folder}
                uid={route.uid}
                onClose={() => {
                  navigate({ folder: route.folder, query: route.query })
                  focusMessageList()
                }}
              />
            )}
          </div>
        </div>
      </main>
      <ShortcutsDialog open={helpOpen} onClose={() => setHelpOpen(false)} />
    </div>
  )
}
