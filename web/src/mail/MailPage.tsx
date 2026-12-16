import {
  Body1,
  Breadcrumb,
  Button,
  BreadcrumbButton,
  BreadcrumbDivider,
  BreadcrumbItem,
  Spinner,
  Subtitle1,
  makeStyles,
  mergeClasses,
  tokens,
} from '@fluentui/react-components'
import { Compose20Regular } from '@fluentui/react-icons'
import { useState } from 'react'
import { useFolders, useMe, useMessages } from '../api/queries'
import { ComposeProvider, useCompose } from '../compose/ComposeContext'
import { newDraft } from '../compose/draft'
import { DEFAULT_FOLDER } from '../routes'
import { useRoute } from '../useRoute'
import { ErrorState } from './ErrorState'
import { FolderNav } from './FolderNav'
import { FolderSearch, SearchResults } from './MailSearch'
import { MessageList } from './MessageList'
import { focusMessageList } from './listFocus'
import { MessageView } from './MessageView'
import { ShortcutsDialog } from './ShortcutsDialog'
import { useShortcutsEnabled } from '../shell/useShortcutsEnabled'
import { useShortcuts } from './useShortcuts'
import { useChangeSync } from './useChangeSync'
import { BulkBar } from './BulkBar'
import { folderLabel, useI18n } from '../i18n/useI18n'

const useStyles = makeStyles({
  page: { display: 'flex', flexGrow: 1, minHeight: 0 },
  content: { display: 'flex', flexDirection: 'column', flexGrow: 1, minWidth: 0, backgroundColor: tokens.colorNeutralBackground2 },
  topRow: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalM, paddingRight: tokens.spacingHorizontalL },
  breadcrumb: { padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalL}`, flexGrow: 1 },
  blades: { display: 'flex', flexGrow: 1, minHeight: 0, gap: tokens.spacingHorizontalS, padding: `0 ${tokens.spacingHorizontalS} ${tokens.spacingVerticalS}` },
  blade: {
    display: 'flex',
    flexDirection: 'column',
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: tokens.shadow4,
  },
  listBlade: { width: '380px', flexShrink: 0, '@media (max-width: 900px)': { width: '100%' } },
  readBlade: { flexGrow: 1, minWidth: 0 },
  hiddenOnNarrow: { '@media (max-width: 900px)': { display: 'none' } },
  bladeTitle: { padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}`, borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  empty: { padding: tokens.spacingHorizontalL, color: tokens.colorNeutralForeground3 },
})

/** The mailbox, with a message being written over it when the user writes one. */
export function MailPage({ navOpen = true }: { navOpen?: boolean }) {
  return (
    <ComposeProvider>
      <Mail navOpen={navOpen} />
    </ComposeProvider>
  )
}

function NewMessageButton() {
  const compose = useCompose()
  // The message is sent from the user's own address, known once /api/me answers.
  const me = useMe()
  const { t } = useI18n()
  return (
    <Button appearance="primary" icon={<Compose20Regular />} disabled={!me.data} onClick={() => compose(newDraft())}>
      {t.mail.newMessage}
    </Button>
  )
}

/** Portal-style layout: folder navigation, then the list and the reading pane as side-by-side blades. */
function Mail({ navOpen }: { readonly navOpen: boolean }) {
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
      <FolderNav open={navOpen} selected={route.folder} onSelect={(folder) => navigate({ folder })} />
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
            <FolderSearch
              key={route.folder}
              folderName={folderName}
              query={route.query}
              onSearch={(query) => navigate(query ? { folder: route.folder, query } : { folder: route.folder })}
            />
            {route.query ? (
              <SearchResults
                key={`${route.folder}?${route.query}`}
                folder={route.folder}
                folderName={folderName}
                query={route.query}
                selectedUid={route.uid}
                onOpen={(uid) => navigate({ folder: route.folder, uid, query: route.query })}
              />
            ) : (
              <FolderMessages
                key={route.folder}
                folder={route.folder}
                label={t.mail.messagesIn(folderName)}
                selectedUid={route.uid}
                onOpen={(uid) => navigate({ folder: route.folder, uid })}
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

interface FolderMessagesProps {
  readonly folder: string
  readonly label: string
  readonly selectedUid?: number
  readonly onOpen: (uid: number) => void
}

function FolderMessages({ folder, label, selectedUid, onOpen }: FolderMessagesProps) {
  const styles = useStyles()
  const { t } = useI18n()
  const messages = useMessages(folder)
  const [checked, setChecked] = useState<ReadonlySet<number>>(() => new Set())
  if (messages.isPending) {
    return <Spinner className={styles.empty} label={t.mail.loadingMessages} />
  }
  if (!messages.data) {
    return <ErrorState error={messages.error} onRetry={() => void messages.refetch()} />
  }
  const all = messages.data.pages.flatMap((page) => page.messages)
  if (all.length === 0) {
    return <Body1 className={styles.empty}>{t.mail.emptyFolder}</Body1>
  }
  // Only rows still in the list stay checked: moved or deleted ones leave.
  const checkedUids = all.filter((m) => checked.has(m.uid)).map((m) => m.uid)
  const onCheck = (uid: number, on: boolean) =>
    setChecked((previous) => {
      const next = new Set(previous)
      if (on) {
        next.add(uid)
      } else {
        next.delete(uid)
      }
      return next
    })
  return (
    <>
    {checkedUids.length > 0 && (
      <BulkBar
        folder={folder}
        uids={checkedUids}
        onSelectAll={() => setChecked(new Set(all.map((m) => m.uid)))}
        onClear={() => setChecked(new Set())}
      />
    )}
    <MessageList
      checked={checked}
      onCheck={onCheck}
      label={label}
      folder={folder}
      footer={
        messages.isFetchNextPageError && (
          <ErrorState error={messages.error} onRetry={() => void messages.fetchNextPage()} />
        )
      }
      messages={all}
      selectedUid={selectedUid}
      hasMore={messages.hasNextPage}
      loadingMore={messages.isFetchingNextPage}
      onOpen={onOpen}
      onLoadMore={() => void messages.fetchNextPage()}
    />
    </>
  )
}
