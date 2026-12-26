# Design system: the webmail's look and layout

> How the webmail and the admin pages look, and the rules that keep every screen the same.
> The code is in `web/src/design/` (tokens, theme, component recipes) and `web/src/ui/` (shared parts).

Related documents: [Architecture](architecture.md) · [Decisions (ADR)](decisions.md)

---

## 1. Direction

The interface takes its direction from modern financial-technology products: calm, precise and
editorial, with one confident accent.

| Trait | Here |
|---|---|
| One indigo for the main action | Primary buttons are solid indigo with white text; links, selection and focus use the same hue |
| Deep navy instead of black | Body text is navy ink; the folder rail and the compose header are solid navy |
| A gradient mesh as the brand's backdrop | Sign-in and the top of the admin pages only, never behind mail or tables |
| Large, light page titles | 24 to 32 px at weight 300, slightly tightened |
| Small, decisive corners | Buttons 4 px, fields 6 px, rows 8 px, cards 12 px |
| Hairlines and soft blue-grey shadows | White cards on a cool off-white page |
| Figures that line up | Tabular numerals for times, sizes and counts |

The reference is a direction, not a copy. The product has its own name and its own mark, two white
airmail stripes on an indigo tile. It uses no other company's name, logo, artwork or typeface.

The components are still [Fluent UI 2](https://react.fluentui.dev): their behavior, keyboard support
and accessibility stay as tested. The design system is a theme and a set of recipes over them.

## 2. Principles

1. **One main action per screen.** Only one button is solid indigo. Everything else is an outline, a
   quiet icon button or a link.
2. **Color has a meaning.** Indigo is where you can act or where you are, red destroys, green is
   healthy, amber warns. The mesh is the one exception: it is decoration, and it carries nothing.
3. **Never color alone.** A state has an icon and a word as well as a color; an unread message has a
   dot and bold text.
4. **Tokens, not values.** A component reads the theme. A color, a corner radius or a frame size is
   written once, in `web/src/design/tokens.ts`.
5. **The same part for the same job.** An empty place, a status, a section and a page header each
   have one shared part (section 6).
6. **Every screen works at 320 px.** One pane at a time on a phone, edge to edge.

## 3. Tokens

### Color

| Role | Light | Dark | Contrast (light) |
|---|---|---|---|
| Text | `#0d253d` | `#e6e9f5` | 15.6 : 1 on white |
| Secondary text | `#273951` | `#c3c8e0` | 11.7 : 1 on white |
| Muted text | `#5b6b84` | `#9aa1c4` | 5.4 : 1 on white, 5.1 : 1 on the page |
| Surface | `#ffffff` | `#121735` | |
| Page | `#f6f9fc` | `#0b0f26` | |
| Primary action | `#533afd`, white text | the same | 6.2 : 1 |
| Link, selection, focus | `#533afd` | `#a9a4ff` | 6.2 : 1 on white |
| Selected row | `#eeedff` | `#242a63` | muted text 4.7 : 1 |
| Folder rail | `#1c1e54` | the same | rail text 9.9 : 1 |
| Success | `#007a3d` | `#4ade8a` | 5.5 : 1 |
| Danger | `#c8102e` | `#ff8a9b` | 5.9 : 1 |
| Warning | `#8a5300` | `#ffd27a` | 5.9 : 1 on its own tint |
| Field border | `#7c8da6` | `#6a73a8` | 3.4 : 1 (WCAG 1.4.11 asks for 3 : 1) |

The mesh stops (cream, sherbet, lavender, indigo, ruby and magenta) are in `tokens.ts` too and are
used by `GradientMesh` and nowhere else.

### Type

- **Family**: Inter (with its optical sizes) for Latin text and Noto Sans Thai for Thai, both
  variable fonts served from the app's own origin (`@fontsource-variable`, OFL 1.1). No font comes
  from another host.
- **Scale**: Fluent's own for body text and controls (14/20). Titles come from `useUiStyles`:

| Style | Size / line (Latin) | Line for Thai | Used by |
|---|---|---|---|
| `display` | 32/40, 26/34 on a phone | 48, 40 on a phone | A page's title (admin) |
| `title` | 24/32 | 38 | A pane's or a form's title |

- **Weight**: light (300) for titles, regular for text, medium for buttons and labels, semibold for
  unread mail and the current place.
- **Thai**: it has marks above and below the line, so it gets taller lines and no letter tightening
  (`':lang(th)'`). Text that people write, such as a subject, is never tightened.

### Shape and depth

| Token | Value | Used by |
|---|---|---|
| `radius.small` | 4 px | Buttons, checkboxes, keys |
| `radius.medium` | 6 px | Fields, folder rows, section links |
| `radius.large` | 8 px | Message rows, notices, menus |
| `radius.surface` | 12 px | Cards and dialogs |
| `radius.pill` | 999 px | Status tags and counts, never buttons |
| `shadow.surface` | 3 px blur, blue-grey | Cards, primary buttons |
| `shadow.raised` | 24 px blur | Menus, popovers |
| `shadow.overlay` | 60 px blur | Dialogs, drawers, the sign-in card |

Spacing is Fluent's 4 px scale: 4, 8, 12, 16, 20, 24, 32. Motion is Fluent's own too: its durations
and curves are not changed.

### Sizes

| Token | Value |
|---|---|
| `size.topBar` | 56 px |
| `size.folderNav` | 232 px |
| `size.listPane` | 400 px, down to 280 px on a smaller screen |
| `size.message` | 960 px, the widest card of an open message |
| `size.page` | 1120 px, the widest admin page |
| `size.formCard` | 400 px, a form alone on a page |
| `size.messageRow` | 84 px (the list is virtual and must know it) |

## 4. Layout

```
┌──────────────────────────────────────────────────────────────┐
│ ☰  mark  Product  ( Mail )( Admin )  [ search ]    account ▾ │  top bar, white
├───────────┬────────────────┬─────────────────────────────────┤
│ New       │ Inbox (12)     │   ┌─────────────────────────┐   │
│ message   │ ─────────────  │   │ Reply  Reply all  …     │   │
│           │ ● sender 21:32 │   │ Subject                 │   │
│ Inbox  12 │   subject      │   │ (avatar) sender         │   │
│ Sent      │   first words… │   │                         │   │
│ Drafts    │                │   │ the message             │   │
│           │                │   └─────────────────────────┘   │
└───────────┴────────────────┴─────────────────────────────────┘
  navy rail    list column        message card on the page
```

- **Top bar**: the folders button, the mark and the product's name, the sections (Mail, Admin; only
  for an admin), the page's search in the middle, the settings gear and the account menu at the end (no gear on a phone). A page puts its own
  part into the bar through `useTopBarSlot` (the mail page puts its search there).
- **Mail**: the navy rail holds the folders and the button that starts a message; the list is a
  white column; the open message is a card in the space that is left. When the rail is closed or the
  screen is narrow, the list's header has the button.
- **Compose**: a 720 px drawer from the end, with a navy header. From, To and Subject are rows with
  the label beside the field; the editor fills the rest.
- **Settings**: a menu of sections beside the section's cards. Each card saves on its own, at its
  foot. On a narrow screen the menu is a page and each section another.
- **Admin**: a centered column (`size.page`) under a mesh band: breadcrumb, a large title with a
  way to switch domain, tabs and the tab's content as cards. A domain's settings are rows that say
  what each is set to; what stops mail or destroys is in a card with a red border.
- **Sign-in**: the mesh behind a slanted backdrop, a headline beside a raised card. On a phone the
  headline sits above the card.
- **Narrow screens** (up to 900 px, `NARROW_MEDIA`): one pane at a time, without margins, radius or
  shadow; the folders open over the mail; the search moves from the bar into the list. Below 360 px
  the bar shows only the mark when the sections are there too.

### Every device

The app is one layout from a 320 px phone to a wide desktop, and the browser tests hold it there.

- **Nothing slides sideways.** A table becomes a list of cards on a narrow screen (`WideTable`):
  the first cell is the card's title and `data-label` names the rest. Tabs wrap instead of
  scrolling. A long address or domain name wraps; in a breadcrumb it ends with an ellipsis.
- **Fingers.** With a coarse pointer or a narrow window (`TOUCH_MEDIA`), buttons, fields and menu
  items are 40 px tall.
- **No zoom on focus.** iOS Safari zooms into a field whose text is under 16 px and does not zoom
  back, so fields use 16 px there.

## 5. Component recipes

The provider hands these to every Fluent component (`web/src/design/componentStyles.ts`), so no
screen restyles a control by itself.

| Component | Recipe |
|---|---|
| Button | 4 px corners, medium weight. `primary` is solid indigo. `secondary` is indigo words in a soft indigo outline. `subtle` is for icons in toolbars |
| Destructive button | `data-tone="danger"`: red outline, or solid red when it is the primary of a confirmation |
| Input, textarea, select, search box | 6 px corners, a full border instead of Fluent's underline, an indigo ring on focus |
| Field label | Medium weight, secondary text |
| Notice (message bar) | 8 px corners |
| Dialog and drawer title | Light, 22 px; a drawer's header and footer are set apart by hairlines |
| Menu | 8 px corners, a hairline and the raised shadow |
| Folder row | No box until hovered; the open folder is a veil of light over the navy |
| Table | Small muted headings, tabular figures, a row that tints on hover |

A recipe's classes are added after a component's own `className`, so a recipe wins over a local
override of the same property. Where an element needs another shape, use a plain element: the
section links in the top bar are `<a>`, not buttons.

## 6. Shared parts

| Part | File | Use it for |
|---|---|---|
| `useUiStyles().surface` | `web/src/ui/styles.ts` | A card a page's content lies on |
| `useUiStyles().section` | `web/src/ui/styles.ts` | A group of settings with its own heading |
| `useUiStyles().column` | `web/src/ui/styles.ts` | A centered page that does not get too wide |
| `useUiStyles().pageHeader` / `pageBody` | `web/src/ui/styles.ts` | The title row of a page and the content under it |
| `useUiStyles().display` / `title` | `web/src/ui/styles.ts` | Page and pane titles |
| `useUiStyles().numeric` / `muted` / `visuallyHidden` | `web/src/ui/styles.ts` | Aligned figures; notes; text for screen readers only |
| `GradientMesh` | `web/src/ui/GradientMesh.tsx` | The brand's backdrop; `soft` where controls stand on it |
| `EmptyState` | `web/src/ui/EmptyState.tsx` | A place with nothing in it: an icon, a sentence, what to do next |
| `StatusIndicator` | `web/src/ui/StatusIndicator.tsx` | The state of a domain, a mailbox or a DNS record |
| `ConfirmDialog` | `web/src/ui/ConfirmDialog.tsx` | A question before a change that is hard to undo; `destructive` when it deletes |
| `Logo` | `web/src/ui/Logo.tsx` | The mark; `web/public/favicon.svg` is the same drawing, and the app icons are the same mark cut for large sizes |

## 7. Rules

**Do**

- Put the action that confirms last in a dialog (Cancel, then the action); put it first in a
  drawer's footer and in a form (Save, then Cancel).
- Use sentence case for every label.
- Give an icon-only button a tooltip that names it.
- Put an action that cannot be undone out of reach of a slip: in a menu or a section of its own,
  never beside an everyday button. Its dialog says what is lost, offers the way that can be undone,
  starts on Cancel, ignores Enter and clicks beside it, and enables the red button only once the
  loss is accepted and the full name is typed. `DeleteMailboxDialog` is the example.
- Show the state of a thing with `StatusIndicator`, not with a colored badge.
- Give a grid that holds a message bar or date fields a column that may shrink
  (`minmax(0, 1fr)`), or a narrow panel is cut off at its edge.
- Check a new screen in light and dark, in English and Thai, and at 320 px.

**Don't**

- Don't add a second solid indigo button to a screen.
- Don't write a color, a radius or a frame size in a component; add a token.
- Don't write a new muted-text or hidden-text style; they are in `useUiStyles`.
- Don't use red for anything but an error or an action that destroys.
- Don't put the mesh behind mail or tables, or text on it without checking the contrast.
- Don't load a font, an icon or a style sheet from another host: the content security policy
  refuses it, and the app must not tell a third party who reads mail.
