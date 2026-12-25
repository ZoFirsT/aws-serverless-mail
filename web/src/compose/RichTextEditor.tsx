import { Label, Toolbar, ToolbarToggleButton, makeStyles, tokens, useId } from '@fluentui/react-components'
import {
  TextBold20Regular,
  TextBulletListLtr20Regular,
  TextItalic20Regular,
  TextNumberListLtr20Regular,
  TextQuote20Regular,
  TextUnderline20Regular,
} from '@fluentui/react-icons'
import type { Editor } from '@tiptap/core'
import { EditorContent, useEditor, useEditorState } from '@tiptap/react'
import type { ReactElement } from 'react'
import { EXTENSIONS, plainTextOf, textToHtml } from './richText'
import { useI18n } from '../i18n/useI18n'
import { useUiStyles } from '../ui/styles'

const useStyles = makeStyles({
  // As tall as the drawer lets it be, and never too small to write in.
  root: { display: 'flex', flexDirection: 'column', flexGrow: 1, flexShrink: 0, paddingTop: tokens.spacingVerticalS },
  frame: {
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
    border: `1px solid ${tokens.colorNeutralStroke2}`,
    borderRadius: tokens.borderRadiusLarge,
    backgroundColor: tokens.colorNeutralBackground1,
    ':focus-within': {
      borderTopColor: tokens.colorCompoundBrandStroke,
      borderRightColor: tokens.colorCompoundBrandStroke,
      borderBottomColor: tokens.colorCompoundBrandStroke,
      borderLeftColor: tokens.colorCompoundBrandStroke,
    },
  },
  toolbar: {
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    backgroundColor: tokens.colorNeutralBackground2,
    borderTopLeftRadius: tokens.borderRadiusLarge,
    borderTopRightRadius: tokens.borderRadiusLarge,
    padding: `${tokens.spacingVerticalXXS} ${tokens.spacingHorizontalXS}`,
  },
  content: {
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
    padding: `${tokens.spacingVerticalM} ${tokens.spacingHorizontalL}`,
    cursor: 'text',
    '& .ProseMirror': {
      outline: 'none',
      flexGrow: 1,
      minHeight: '264px',
      whiteSpace: 'pre-wrap',
      lineHeight: '22px',
    },
    '& p': { margin: 0 },
    '& blockquote': {
      margin: `${tokens.spacingVerticalXS} 0`,
      paddingLeft: tokens.spacingHorizontalM,
      borderLeft: `3px solid ${tokens.colorBrandStroke2}`,
      color: tokens.colorNeutralForeground2,
    },
  },
})

/** What the message holds: HTML for clients that show it, and the same as plain text. */
export interface MessageBody {
  readonly text: string
  readonly html: string
}

interface RichTextEditorProps {
  /** The draft's text when the form opened; quoted lines become a quote. */
  readonly initialText: string
  /** A saved draft's HTML, which keeps its formatting; the editor drops what it does not support. */
  readonly initialHtml?: string
  readonly autoFocus: boolean
  readonly onChange: (body: MessageBody) => void
}

type Format = 'bold' | 'italic' | 'underline' | 'bulletList' | 'orderedList' | 'blockquote'

interface Tool {
  readonly name: Format
  readonly label: 'bold' | 'italic' | 'underline' | 'bulletList' | 'numberedList' | 'quote'
  readonly icon: ReactElement
  readonly run: (editor: Editor) => void
}

const TOOLS: readonly Tool[] = [
  {
    name: 'bold',
    label: 'bold',
    icon: <TextBold20Regular />,
    run: (e) => e.chain().focus().toggleBold().run(),
  },
  {
    name: 'italic',
    label: 'italic',
    icon: <TextItalic20Regular />,
    run: (e) => e.chain().focus().toggleItalic().run(),
  },
  {
    name: 'underline',
    label: 'underline',
    icon: <TextUnderline20Regular />,
    run: (e) => e.chain().focus().toggleUnderline().run(),
  },
  {
    name: 'bulletList',
    label: 'bulletList',
    icon: <TextBulletListLtr20Regular />,
    run: (e) => e.chain().focus().toggleBulletList().run(),
  },
  {
    name: 'orderedList',
    label: 'numberedList',
    icon: <TextNumberListLtr20Regular />,
    run: (e) => e.chain().focus().toggleOrderedList().run(),
  },
  {
    name: 'blockquote',
    label: 'quote',
    icon: <TextQuote20Regular />,
    run: (e) => e.chain().focus().toggleBlockquote().run(),
  },
]

function activeFormats(editor: Editor | null): ReadonlySet<Format> {
  return new Set(editor ? TOOLS.filter((t) => editor.isActive(t.name)).map((t) => t.name) : [])
}

/** The message body: a small formatting toolbar over a TipTap editor. */
export function RichTextEditor({ initialText, initialHtml, autoFocus, onChange }: RichTextEditorProps) {
  const styles = useStyles()
  const ui = useUiStyles()
  const { t } = useI18n()
  const labelId = useId('message-label')
  const editor = useEditor({
    extensions: EXTENSIONS,
    content: initialHtml ?? textToHtml(initialText),
    // Keeps the spaces of quoted and forwarded text.
    parseOptions: { preserveWhitespace: 'full' },
    // A reply starts above the quote.
    autofocus: autoFocus ? 'start' : false,
    editorProps: {
      attributes: {
        role: 'textbox',
        'aria-multiline': 'true',
        'aria-labelledby': labelId,
        spellcheck: 'true',
      },
    },
    onUpdate: ({ editor: e }) => onChange({ text: plainTextOf(e), html: e.getHTML() }),
  })
  const active = useEditorState({
    editor,
    selector: ({ editor: e }) => activeFormats(e),
  })

  return (
    <div className={styles.root}>
      {/* The box is plainly the message: its name is for those who cannot see it. */}
      <Label id={labelId} className={ui.visuallyHidden}>
        {t.compose.message}
      </Label>
      <div className={styles.frame}>
        <Toolbar aria-label={t.compose.formatting} size="small" className={styles.toolbar} checkedValues={{ format: [...(active ?? [])] }}>
          {TOOLS.map((tool) => (
            <ToolbarToggleButton
              key={tool.name}
              name="format"
              value={tool.name}
              appearance="subtle"
              aria-label={t.compose[tool.label]}
              title={t.compose[tool.label]}
              icon={tool.icon}
              disabled={!editor}
              // A pointer leaves the caret and selection in the message.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor && tool.run(editor)}
            />
          ))}
        </Toolbar>
        <EditorContent editor={editor} className={styles.content} />
      </div>
    </div>
  )
}
