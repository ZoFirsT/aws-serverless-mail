# Design system: the webmail's look and layout

> How the webmail and the admin pages look, and the rules that keep every screen the same.
> The code is in `web/src/design/` (tokens, theme, component recipes) and `web/src/ui/` (shared parts).

Related documents: [Architecture](architecture.md) · [Decisions (ADR)](decisions.md)

---

## 1. Direction

The interface takes its direction from Amazon's own websites: the AWS console and its open design
system ([Cloudscape](https://cloudscape.design)), the AWS marketing site and the Amazon store. What
those sites share is what this one uses:

| Trait | Here |
|---|---|
| An ink-navy bar at the top that never changes | The top bar is the same in light and dark mode |
| A warm orange for the one main action | Primary buttons are orange with ink text |
| Blue for links, selection and focus | The open folder, the open message, tabs, checkboxes, the focus ring |
| Pill buttons and soft, rounded surfaces | Buttons 20 px, fields 8 px, notices 12 px, surfaces 16 px |
| Dense, readable text | 14 px body on a 20 px line, bold headings |
| Paper on a quiet canvas | White panes with a light shadow on a cool grey page |

The reference is a direction, not a copy. The product has its own name and its own mark, an ink
envelope on an orange tile. It uses no Amazon or AWS name, logo or artwork, and not the Amazon Ember
typeface, which is not licensed for others.

The components are still [Fluent UI 2](https://react.fluentui.dev): their behavior, keyboard support
and accessibility stay as tested. The design system is a theme and a set of recipes over them.

## 2. Principles

1. **One main action per screen.** Only one button is orange. Everything else is an outline, a quiet
   icon button or a link.
2. **Color has a meaning.** Orange starts something, blue is where you are or can go, red destroys,
   green is healthy. No color is decoration only.
3. **Never color alone.** A state has an icon and a word as well as a color; an unread message has a
   dot and bold text.
4. **Tokens, not values.** A component reads the theme. A hex value, a radius or a fixed size is
   written once, in `web/src/design/tokens.ts`.
5. **The same part for the same job.** An empty place, a status, a section and a page header each
   have one shared part (section 6).
6. **Every screen works at 320 px.** One pane at a time on a phone, edge to edge.

## 3. Tokens

### Color

| Role | Light | Dark | Contrast (light) |
|---|---|---|---|
| Text | `#0f141a` | `#dedee3` | |
| Secondary text | `#424650` | `#c6c6cd` | 9.4 : 1 on white |
| Muted text | `#656871` | `#a4a4ad` | 5.6 : 1 on white, 5.2 : 1 on the canvas |
| Surface | `#ffffff` | `#161d26` | |
| Canvas | `#f6f6f9` | `#0f141a` | |
| Top bar | `#161d26` | `#161d26` | bar text 12.6 : 1 |
| Primary action | `#ff9900`, ink text | the same | 8.6 : 1 |
| Link, selection, focus | `#006ce0` | `#42b4ff` | 5.0 : 1 on white |
| Selected row | `#f0fbff` | `#001129` | |
| Success | `#00802f` | `#2bb534` | 5.1 : 1 |
| Danger | `#db0000` | `#ff7a7a` | 5.2 : 1 |
| Warning | `#855900` | `#fbd332` | 6.1 : 1 |
| Field border | `#8c8c94` | `#8c8c94` | 3.3 : 1 (WCAG 1.4.11 asks for 3 : 1) |

Text on the orange button is ink, never white: white on `#ff9900` does not reach 4.5 : 1.

### Type

- **Family**: Open Sans for Latin text and Noto Sans Thai for Thai, both variable fonts served from
  the app's own origin (`@fontsource-variable`, OFL 1.1). No font comes from another host.
- **Scale**: Fluent's own. Body 14/20; a page's title `Title3` (24/32); a pane's title `Subtitle1`
  (20/28); a section's heading `Subtitle2` (16/22); notes `Caption1` (12/16).
- **Weight**: regular for text, semibold for labels, headings and unread mail.

### Shape and depth

| Token | Value | Used by |
|---|---|---|
| `radius.small` | 4 px | Checkboxes, keys |
| `radius.medium` | 8 px | Fields, menus, folder rows |
| `radius.large` | 12 px | Notices, sections |
| `radius.surface` | 16 px | Panes, cards, dialogs |
| `radius.pill` | 20 px | Buttons |
| `shadow.surface` | hairline and a soft 8 px blur | Panes |
| `shadow.raised` | 20 px blur | Menus, popovers |
| `shadow.overlay` | 36 px blur | Dialogs, drawers |

Spacing is Fluent's 4 px scale: 4, 8, 12, 16, 20, 24, 32. Motion is Fluent's own too: its durations and curves are not changed.

### Sizes

| Token | Value |
|---|---|
| `size.topBar` | 48 px |
| `size.folderNav` | 248 px |
| `size.listPane` | 400 px |
| `size.readable` | 720 px, the widest a column of settings gets |
| `size.formCard` | 400 px, a form alone on a page |
| `size.messageRow` | 76 px (the list is virtual and must know it) |

## 4. Layout

```
┌──────────────────────────────────────────────────────────────┐
│ ☰  mark  Product   [ sections ]   [ search ]        account ▾ │  top bar, ink
├───────────┬───────────────────┬──────────────────────────────┤
│ New       │ Inbox  12 unread  │  Reply  Reply all  Forward …  │
│ message   │ ─────────────────  │ ───────────────────────────── │
│           │ ● sender     21:32 │  Subject                      │
│ Inbox  12 │   subject          │  (avatar) sender <address>    │
│ Sent      │   first words…     │                               │
│ Drafts    │                    │  the message                  │
└───────────┴───────────────────┴──────────────────────────────┘
  folders on    list pane            reading pane
  the canvas    (surface)            (surface)
```

- **Top bar**: the folders button, the mark and the product's name, the sections (Mail, Admin; only
  for an admin), the page's search in the middle, the account menu at the end. A page puts its own
  part into the bar through `useTopBarSlot` (the mail page puts its search there).
- **Mail**: the folders lie on the canvas; the list and the message are two surfaces beside each
  other. The button that starts a message stands above the folders; when the folders are closed or
  the screen is narrow, the list's header has it.
- **Admin**: a breadcrumb, then one surface with a page header, tabs and the tab's content. Settings
  in a tab are sections no wider than `size.readable`.
- **Sign-in**: the mark and the name above one card, a little above the middle of the page. The
  page scrolls when a step is taller than the screen.
- **Narrow screens** (up to 900 px, `NARROW_MEDIA`): one pane at a time, without margins, radius or
  shadow; the folders open over the mail; the search moves from the bar into the list.

## 5. Component recipes

The provider hands these to every Fluent component (`web/src/design/componentStyles.ts`), so no
screen restyles a control by itself.

| Component | Recipe |
|---|---|
| Button | A pill. `primary` is orange with ink text. `secondary` is a blue outline. `subtle` is for icons in toolbars |
| Destructive button | `data-tone="danger"`: red outline, or solid red when it is the primary of a confirmation |
| Input, textarea, select, search box | 8 px corners, a full border instead of Fluent's underline, a blue ring on focus |
| Field label | Semibold |
| Notice (message bar) | 12 px corners |
| Folder row | No box until hovered; the open folder is tinted blue, with no marker beside it |
| Table header | Semibold, secondary text |

A recipe's classes are added after a component's own `className`, so a recipe wins over a local
override of the same property. Where an element needs another shape, use a plain element: the
section links in the top bar are `<a>`, not buttons.

## 6. Shared parts

| Part | File | Use it for |
|---|---|---|
| `useUiStyles().surface` | `web/src/ui/styles.ts` | Whatever a page's content lies on |
| `useUiStyles().pageHeader` / `pageBody` | `web/src/ui/styles.ts` | The title row of a page and the content under it |
| `useUiStyles().section` | `web/src/ui/styles.ts` | A group of settings with its own heading |
| `useUiStyles().muted` / `visuallyHidden` | `web/src/ui/styles.ts` | Notes; text for screen readers only |
| `EmptyState` | `web/src/ui/EmptyState.tsx` | A place with nothing in it: an icon, a sentence, what to do next |
| `StatusIndicator` | `web/src/ui/StatusIndicator.tsx` | The state of a domain, a mailbox or a DNS record |
| `ConfirmDialog` | `web/src/ui/ConfirmDialog.tsx` | A question before a change that is hard to undo; `destructive` when it deletes |
| `Logo` | `web/src/ui/Logo.tsx` | The mark; `web/public/favicon.svg` and the app icons are the same drawing |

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
- Check a new screen in light and dark, in English and Thai, and at 320 px.

**Don't**

- Don't add a second orange button to a screen.
- Don't write a hex value, a radius or a pixel size in a component; add a token.
- Don't write a new muted-text or hidden-text style; they are in `useUiStyles`.
- Don't use red for anything but an error or an action that destroys.
- Don't load a font, an icon or a style sheet from another host: the content security policy
  refuses it, and the app must not tell a third party who reads mail.
