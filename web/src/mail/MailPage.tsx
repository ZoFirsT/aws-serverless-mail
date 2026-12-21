import { Button, Caption1, Subtitle1, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { Compose20Filled, MailRead48Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { createPortal } from 'react-dom'
import { useFolders, useMe } from '../api/queries'
import { ComposeProvider, useCompose } from '../compose/ComposeContext'
import { newDraft } from '../compose/draft'
import { size } from '../design/tokens'
import { useRoute } from '../useRoute'
import { FolderNav } from './FolderNav'
import { FolderSearch, SearchResults } from './MailSearch'
import { useSearchText } from './useSearchText'
import { focusMessageList } from './listFocus'
import { MessageView } from './MessageView'
import { ShortcutsDialog } from './ShortcutsDialog'
import { NARROW_MEDIA } from '../shell/useNarrow'
import { useShortcutsEnabled } from '../shell/useShortcutsEnabled'
import { useTopBarSlot } from '../shell/useTopBarSlot'
import { useShortcuts } from './useShortcuts'
import { useChangeSync } from './useChangeSync'
import { FolderMessages } from './FolderMessages'
import { folderLabel, useI18n } from '../i18n/useI18n'
import { EmptyState } from '../ui/EmptyState'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  // Clipped sideways, so nothing too wide can slide the whole page (#114).
  page: { display: 'flex', flexGrow: 1, minHeight: 0, overflowX: 'clip', backgroundColor: tokens.colorNeutralBackground2 },
  // The panes lie on the canvas with air around them; on a phone one pane is the whole screen.
  content: {
    display: 'flex',
    flexGrow: 1,
    minWidth: 0,
    minHeight: 0,
    gap: tokens.spacingHorizontalM,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalM} ${tokens.spacingVerticalM} 0`,
    [NARROW_MEDIA]: { padding: 0 },
  },
  // Without the folders beside it, the first pane keeps off the window's edge.
  contentAlone: { paddingLeft: tokens.spacingHorizontalM, [NARROW_MEDIA]: { paddingLeft: 0 } },
  pane: { display: 'flex', flexDirection: 'column', minHeight: 0, overflow: 'hidden' },
  listPane: { width: size.listPane, flexShrink: 0, [NARROW_MEDIA]: { width: '100%' } },
  readPane: { flexGrow: 1, minWidth: 0 },
  hiddenOnNarrow: { [NARROW_MEDIA]: { display: 'none' } },
  paneHeader: {
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    minHeight: '32px',
    padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalL} ${tokens.spacingVerticalM}`,
  },
  // The folder's name, and beside it how much of it is unread.
  titles: { display: 'flex', alignItems: 'baseline', columnGap: tokens.spacingHorizontalS, flexGrow: 1, minWidth: 0 },
  unread: { flexShrink: 0, color: tokens.colorNeutralForeground3 },
  title: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  newMessage: { flexShrink: 0, whiteSpace: 'nowrap' },
  // Above the folders the button is as wide as they are.
  newMessageWide: { width: '100%', minHeight: '40px' },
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

function NewMessageButton({ wide = false }: { readonly wide?: boolean }) {
  const styles = useStyles()
  const compose = useCompose()
  // The message is sent from the user's own address, known once /api/me answers.
  const me = useMe()
  const { t } = useI18n()
  return (
    <Button
      className={mergeClasses(styles.newMessage, wide && styles.newMessageWide)}
      appearance="primary"
      icon={<Compose20Filled />}
      disabled={!me.data}
      onClick={() => compose(newDraft())}
    >
      {t.mail.newMessage}
    </Button>
  )
}

/** The folders, then the list and the message being read as two panes side by side. */
function Mail({ navOpen, navOverlay, onCloseNav }: MailProps) {
  const styles = useStyles()
  const ui = useUiStyles()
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

  // The button that starts a message stands above the folders while they are
  // beside the mail; otherwise the list has it, so it is always there (#114).
  const foldersBeside = navOpen && !navOverlay
  // The search has the middle of the top bar; a narrow bar has no room for it.
  const topBar = useTopBarSlot()
  const searchInBar = topBar !== null && !navOverlay
  const [searchText, setSearchText] = useSearchText(route.folder, route.query ?? '')
  const search = (
    <FolderSearch
      placement={searchInBar ? 'bar' : 'pane'}
      folderName={folderName}
      query={route.query}
      text={searchText}
      onTextChange={setSearchText}
      onSearch={(query) => navigate(query ? { folder: route.folder, query } : { folder: route.folder })}
    />
  )

  return (
    <div className={styles.page}>
      <FolderNav
        open={navOpen}
        overlay={navOverlay}
        selected={route.folder}
        onSelect={(folder) => navigate({ folder })}
        onClose={onCloseNav}
        header={foldersBeside ? <NewMessageButton wide /> : undefined}
      />
      <main className={mergeClasses(styles.content, !foldersBeside && styles.contentAlone)}>
        <section
          aria-label={folderName}
          className={mergeClasses(ui.surface, styles.pane, styles.listPane, route.uid !== undefined && styles.hiddenOnNarrow)}
        >
          <div className={styles.paneHeader}>
            <div className={styles.titles}>
              <Subtitle1 as="h1" className={styles.title}>
                {route.query ? t.search.title(folderName) : folderName}
              </Subtitle1>
              {!route.query && current && current.unseen > 0 && <Caption1 className={styles.unread}>{t.folders.unread(current.unseen)}</Caption1>}
            </div>
            {!foldersBeside && <NewMessageButton />}
          </div>
          {searchInBar ? createPortal(search, topBar) : search}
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
        <div className={mergeClasses(ui.surface, styles.pane, styles.readPane, route.uid === undefined && styles.hiddenOnNarrow)}>
          {route.uid === undefined ? (
            <EmptyState fill icon={<MailRead48Regular />}>
              {t.mail.selectMessage}
            </EmptyState>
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
      </main>
      <ShortcutsDialog open={helpOpen} onClose={() => setHelpOpen(false)} />
    </div>
  )
}
