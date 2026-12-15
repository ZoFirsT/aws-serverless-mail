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

const useStyles = makeStyles({
  frame: {
    border: `1px solid ${tokens.colorNeutralStroke1}`,
    borderRadius: tokens.borderRadiusMedium,
    backgroundColor: tokens.colorNeutralBackground1,
    ':focus-within': { borderBottomColor: tokens.colorCompoundBrandStroke },
  },
  toolbar: { borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  content: {
    padding: `${tokens.spacingVerticalS} ${tokens.spacingHorizontalM}`,
    '& .ProseMirror': {
      outline: 'none',
      minHeight: '264px',
      whiteSpace: 'pre-wrap',
    },
    '& p': { margin: 0 },
    '& blockquote': {
      margin: `${tokens.spacingVerticalXS} 0`,
      paddingLeft: tokens.spacingHorizontalM,
      borderLeft: `3px solid ${tokens.colorNeutralStroke1}`,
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
  readonly label: string
  readonly icon: ReactElement
  readonly run: (editor: Editor) => void
}

const TOOLS: readonly Tool[] = [
  {
    name: 'bold',
    label: 'Bold',
    icon: <TextBold20Regular />,
    run: (e) => e.chain().focus().toggleBold().run(),
  },
  {
    name: 'italic',
    label: 'Italic',
    icon: <TextItalic20Regular />,
    run: (e) => e.chain().focus().toggleItalic().run(),
  },
  {
    name: 'underline',
    label: 'Underline',
    icon: <TextUnderline20Regular />,
    run: (e) => e.chain().focus().toggleUnderline().run(),
  },
  {
    name: 'bulletList',
    label: 'Bulleted list',
    icon: <TextBulletListLtr20Regular />,
    run: (e) => e.chain().focus().toggleBulletList().run(),
  },
  {
    name: 'orderedList',
    label: 'Numbered list',
    icon: <TextNumberListLtr20Regular />,
    run: (e) => e.chain().focus().toggleOrderedList().run(),
  },
  {
    name: 'blockquote',
    label: 'Quote',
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
    <div>
      <Label id={labelId}>Message</Label>
      <div className={styles.frame}>
        <Toolbar aria-label="Formatting" size="small" className={styles.toolbar} checkedValues={{ format: [...(active ?? [])] }}>
          {TOOLS.map((tool) => (
            <ToolbarToggleButton
              key={tool.name}
              name="format"
              value={tool.name}
              appearance="subtle"
              aria-label={tool.label}
              title={tool.label}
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
