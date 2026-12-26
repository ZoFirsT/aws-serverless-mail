import { Button, Caption1, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { Compose20Filled, MailRead48Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { createPortal } from 'react-dom'
import { useFolders, useMe } from '../api/queries'
import { ComposeProvider, useCompose } from '../compose/ComposeContext'
import { newDraft } from '../compose/draft'
import { radius, rail, size } from '../design/tokens'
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
  // The list is a column of its own, edge to edge; the message being read is a card on the canvas.
  content: { display: 'flex', flexGrow: 1, minWidth: 0, minHeight: 0 },
  pane: { display: 'flex', flexDirection: 'column', minHeight: 0, overflow: 'hidden' },
  listPane: {
    width: size.listPane,
    flexShrink: 0,
    backgroundColor: tokens.colorNeutralBackground1,
    borderRight: `1px solid ${tokens.colorNeutralStroke2}`,
    [NARROW_MEDIA]: { width: '100%', borderRightStyle: 'none' },
  },
  readPane: { flexGrow: 1, minWidth: 0, padding: tokens.spacingHorizontalL, [NARROW_MEDIA]: { padding: 0 } },
  card: { flexGrow: 1, width: '100%', maxWidth: size.message, marginLeft: 'auto', marginRight: 'auto' },
  hiddenOnNarrow: { [NARROW_MEDIA]: { display: 'none' } },
  paneHeader: {
    display: 'flex',
    // On a narrow phone the button goes under the folder's name rather than cutting it short.
    flexWrap: 'wrap',
    // Never squeezed by the list under it, so the wrapped button keeps its own line.
    flexShrink: 0,
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    minHeight: '40px',
    padding: `${tokens.spacingVerticalL} ${tokens.spacingHorizontalL} ${tokens.spacingVerticalS} ${tokens.spacingHorizontalXL}`,
  },
  // The folder's name, and beside it how much of it is unread. It asks for no more than
  // the name's width, so the count goes under it before the button leaves the line.
  titles: {
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    columnGap: tokens.spacingHorizontalS,
    flexGrow: 1,
    width: 'min-content',
    minWidth: 0,
  },
  unread: {
    flexShrink: 0,
    padding: `0 ${tokens.spacingHorizontalS}`,
    borderRadius: radius.pill,
    color: tokens.colorBrandForeground2,
    backgroundColor: tokens.colorBrandBackground2,
    fontWeight: tokens.fontWeightMedium,
    fontVariantNumeric: 'tabular-nums',
  },
  title: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  newMessage: { flexShrink: 0, whiteSpace: 'nowrap' },
  // Above the folders the button is as wide as they are.
  newMessageWide: {
    width: '100%',
    minHeight: '40px',
    // Said this way to win over the button recipe's shadow; a focused button keeps Fluent's ring.
    '&:not([data-fui-focus-visible])': { boxShadow: rail.edge },
    '--colorStrokeFocus2': rail.focus,
  },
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
      <main className={styles.content}>
        <section aria-label={folderName} className={mergeClasses(styles.pane, styles.listPane, route.uid !== undefined && styles.hiddenOnNarrow)}>
          <div className={styles.paneHeader}>
            <div className={styles.titles}>
              <h1 className={mergeClasses(ui.title, styles.title)}>{route.query ? t.search.title(folderName) : folderName}</h1>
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
        <div className={mergeClasses(styles.pane, styles.readPane, route.uid === undefined && styles.hiddenOnNarrow)}>
          {route.uid === undefined ? (
            <EmptyState fill icon={<MailRead48Regular />}>
              {t.mail.selectMessage}
            </EmptyState>
          ) : (
            <div className={mergeClasses(ui.surface, styles.pane, styles.card)}>
              <MessageView
                key={`${route.folder}/${route.uid}`}
                folder={route.folder}
                uid={route.uid}
                onClose={() => {
                  navigate({ folder: route.folder, query: route.query })
                  focusMessageList()
                }}
              />
            </div>
          )}
        </div>
      </main>
      <ShortcutsDialog open={helpOpen} onClose={() => setHelpOpen(false)} />
    </div>
  )
}
