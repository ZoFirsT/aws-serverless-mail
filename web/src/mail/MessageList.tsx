import { Avatar, Body1, Body1Strong, Button, Caption1, Checkbox, makeStyles, mergeClasses, tokens } from '@fluentui/react-components'
import { Attach16Regular, Flag16Filled } from '@fluentui/react-icons'
import { useVirtualizer } from '@tanstack/react-virtual'
import { type KeyboardEvent, type ReactNode, useRef } from 'react'
import type { MessageSummary } from '../api/types'
import { handleInAppClick } from '../links'
import { MESSAGE_LIST_ID } from './listFocus'
import { formatRoute } from '../routes'
import { formatAddresses, formatListDate, isFlagged, isUnread } from './format'
import { shortcutKey } from './shortcutKey'
import { useShortcutsEnabled } from '../shell/useShortcutsEnabled'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'
import { radius, size } from '../design/tokens'

const ROW_HEIGHT = size.messageRow
/** The air between two rows, taken out of the row's own height. */
const ROW_GAP = 4

const useStyles = makeStyles({
  scroller: { flexGrow: 1, overflowY: 'auto', minHeight: 0, paddingTop: tokens.spacingVerticalXS },
  list: { position: 'relative', margin: 0, padding: 0, listStyle: 'none', ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}` } },
  // Each row is a soft tile; the whole of it, box and link, shows hover and open alike.
  item: {
    position: 'absolute',
    left: tokens.spacingHorizontalS,
    right: tokens.spacingHorizontalS,
    display: 'flex',
    alignItems: 'center',
    boxSizing: 'border-box',
    height: `${ROW_HEIGHT - ROW_GAP}px`,
    borderRadius: radius.large,
    ':hover': { backgroundColor: tokens.colorNeutralBackground1Hover },
  },
  check: { flexShrink: 0, paddingLeft: tokens.spacingHorizontalXS },
  row: {
    flexGrow: 1,
    minWidth: 0,
    boxSizing: 'border-box',
    color: 'inherit',
    textDecoration: 'none',
    height: '100%',
    padding: `0 ${tokens.spacingHorizontalM} 0 ${tokens.spacingHorizontalXS}`,
    borderRadius: radius.large,
    cursor: 'pointer',
    display: 'flex',
    alignItems: 'center',
    gap: tokens.spacingHorizontalM,
    ':focus-visible': { outline: `2px solid ${tokens.colorStrokeFocus2}`, outlineOffset: '-2px' },
  },
  // Without boxes the avatar keeps the same distance from the edge.
  rowAlone: { paddingLeft: tokens.spacingHorizontalM },
  avatar: { flexShrink: 0 },
  text: { flexGrow: 1, minWidth: 0, display: 'grid', gridTemplateColumns: '1fr auto', columnGap: tokens.spacingHorizontalS, rowGap: '1px' },
  // The open message: the tint and the bar of a selected item.
  selected: {
    backgroundColor: tokens.colorNeutralBackground1Selected,
    boxShadow: `inset 3px 0 0 ${tokens.colorCompoundBrandStroke}`,
    ':hover': { backgroundColor: tokens.colorNeutralBackground1Selected },
  },
  ellipsis: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  who: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalXS, minWidth: 0 },
  // An unread message: a dot, and its sender and subject in bold.
  dot: { flexShrink: 0, width: '8px', height: '8px', borderRadius: tokens.borderRadiusCircular, backgroundColor: tokens.colorCompoundBrandBackground },
  meta: { display: 'flex', alignItems: 'center', gap: tokens.spacingHorizontalXS, color: tokens.colorNeutralForeground3, fontVariantNumeric: 'tabular-nums' },
  metaUnread: { color: tokens.colorBrandForeground1, fontWeight: tokens.fontWeightSemibold },
  wholeRow: { gridColumn: '1 / -1' },
  read: { color: tokens.colorNeutralForeground2 },
  snippet: { color: tokens.colorNeutralForeground3 },
  more: { margin: tokens.spacingVerticalM, alignSelf: 'center' },
  flag: { color: tokens.colorPaletteRedForeground1 },
  footer: { display: 'flex', flexDirection: 'column', alignItems: 'center', padding: tokens.spacingVerticalS },
})

/** Folders of my own mail: every row is from me, so it names who it is to. */
const OUTGOING_FOLDERS: readonly string[] = ['sent', 'drafts']

/** Who a row is about: shown on it, read out for it, and named by its box. */
interface Correspondents {
  readonly shown: string
  readonly row: string
  readonly box: string
  /** The first of them, whose initials stand in the row's avatar. */
  readonly first: string
}

function correspondentsOf(message: MessageSummary, folder: string, t: Messages): Correspondents {
  const subject = message.subject || t.common.noSubject
  if (OUTGOING_FOLDERS.includes(folder)) {
    const to = formatAddresses(message.to, t.mail.noRecipient)
    return {
      shown: message.to.length > 0 ? t.mail.toShort(to) : to,
      row: t.mail.rowTo(to),
      box: t.bulk.selectTo(subject, to),
      first: formatAddresses(message.to.slice(0, 1), ''),
    }
  }
  const from = formatAddresses(message.from, t.mail.unknownSender)
  return { shown: from, row: t.mail.rowFrom(from), box: t.bulk.select(subject, from), first: formatAddresses(message.from.slice(0, 1), '') }
}

function describe(message: MessageSummary, who: string, isChecked: boolean, t: Messages): string {
  const parts = [
    isUnread(message.flags) ? t.mail.rowUnread : '',
    who,
    `${message.subject || t.common.noSubject}.`,
    message.hasAttachments ? t.mail.rowAttachments : '',
    isFlagged(message.flags) ? t.mail.rowFlagged : '',
    isChecked ? t.mail.rowSelected : '',
  ]
  return parts.filter(Boolean).join(t.mail.rowSeparator)
}

/** Whether a key on a row turns its box on or off: Space, or x while the single-key shortcuts are on. */
function togglesBox(event: KeyboardEvent, shortcutsOn: boolean): boolean {
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.repeat) {
    return false
  }
  if (event.key === ' ') {
    return !(event.target instanceof HTMLInputElement) // the box itself takes Space
  }
  return shortcutsOn && shortcutKey(event) === 'x'
}

interface MessageListProps {
  readonly label: string
  readonly folder: string
  readonly messages: readonly MessageSummary[]
  readonly selectedUid?: number
  readonly hasMore: boolean
  readonly loadingMore: boolean
  readonly onOpen: (uid: number) => void
  readonly onLoadMore: () => void
  /** Shown under the list, such as an error from loading older messages. */
  readonly footer?: ReactNode
  /** The search the list shows, kept in each row's link (#23). */
  readonly query?: string
  /** Checked rows, for actions on several messages (#75); no boxes without it. */
  readonly checked?: ReadonlySet<number>
  readonly onCheck?: (uid: number, checked: boolean) => void
}

/**
 * Virtualized, so a folder with thousands of messages stays fast. Each row is
 * a real link, so it can open in a new tab and works from the keyboard.
 */
export function MessageList(props: MessageListProps) {
  const { label, folder, messages, selectedUid, hasMore, loadingMore, onOpen, onLoadMore, footer, query, checked, onCheck } = props
  const styles = useStyles()
  const { t, locale } = useI18n()
  const shortcutsOn = useShortcutsEnabled()
  const scroller = useRef<HTMLDivElement>(null)
  // The app does not use the React Compiler, so the virtualizer's unstable functions are fine.
  // eslint-disable-next-line react/incompatible-library
  const virtualizer = useVirtualizer({
    count: messages.length,
    getScrollElement: () => scroller.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 8,
  })

  return (
    <div ref={scroller} className={styles.scroller}>
      <ul id={MESSAGE_LIST_ID} tabIndex={-1} aria-label={label} className={styles.list} style={{ height: `${virtualizer.getTotalSize()}px` }}>
        {virtualizer.getVirtualItems().map((item) => {
          const message = messages[item.index]
          if (!message) {
            return null
          }
          const unread = isUnread(message.flags)
          const selected = message.uid === selectedUid
          const isChecked = checked?.has(message.uid) ?? false
          const who = correspondentsOf(message, folder, t)
          const Line = unread ? Body1Strong : Body1
          return (
            <li
              key={message.uid}
              className={mergeClasses(styles.item, selected && styles.selected)}
              aria-setsize={messages.length}
              aria-posinset={item.index + 1}
              style={{ transform: `translateY(${item.start}px)` }}
              onKeyDown={(event) => {
                if (onCheck && togglesBox(event, shortcutsOn)) {
                  event.preventDefault()
                  onCheck(message.uid, !isChecked)
                }
              }}
            >
              {onCheck && (
                <Checkbox
                  className={styles.check}
                  // The link is the row's one tab stop; Space or x there turns the box on and off.
                  tabIndex={-1}
                  aria-label={who.box}
                  checked={isChecked}
                  onChange={(_, data) => onCheck(message.uid, data.checked === true)}
                />
              )}
              <a
                href={formatRoute({ folder, uid: message.uid, query })}
                aria-label={describe(message, who.row, isChecked, t)}
                aria-current={selected ? 'true' : undefined}
                aria-keyshortcuts={onCheck ? (shortcutsOn ? 'Space x' : 'Space') : undefined}
                className={mergeClasses(styles.row, !onCheck && styles.rowAlone)}
                onClick={(event) => handleInAppClick(event, () => onOpen(message.uid))}
              >
                <Avatar aria-hidden className={styles.avatar} name={who.first || undefined} color="colorful" size={40} />
                <span className={styles.text}>
                  <span className={styles.who}>
                    {unread && <span className={styles.dot} />}
                    <Line className={mergeClasses(styles.ellipsis, !unread && styles.read)}>{who.shown}</Line>
                  </span>
                  <Caption1 className={mergeClasses(styles.meta, unread && styles.metaUnread)}>
                    {isFlagged(message.flags) && <Flag16Filled aria-hidden className={styles.flag} />}
                    {message.hasAttachments && <Attach16Regular aria-hidden />}
                    {formatListDate(message.internalDate, new Date(), locale)}
                  </Caption1>
                  <Line className={mergeClasses(styles.wholeRow, styles.ellipsis, !unread && styles.read)}>{message.subject || t.common.noSubject}</Line>
                  <Caption1 className={mergeClasses(styles.wholeRow, styles.snippet, styles.ellipsis)}>{message.snippet}</Caption1>
                </span>
              </a>
            </li>
          )
        })}
      </ul>
      <div className={styles.footer}>
        {footer}
        {hasMore && (
          <Button className={styles.more} appearance="subtle" disabled={loadingMore} onClick={onLoadMore}>
            {t.mail.loadOlder}
          </Button>
        )}
      </div>
    </div>
  )
}
