import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'

// Vitest runs without globals, so Testing Library cannot register cleanup itself.
afterEach(cleanup)

// findBy* and waitFor give up after 1 s by default, too soon on a busy machine or CI runner.
configure({ asyncUtilTimeout: 5000 })

// jsdom has no layout. The message list is virtualized and only renders rows
// that fit, so give every element a size and a no-op ResizeObserver.
class NoopResizeObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
globalThis.ResizeObserver ??= NoopResizeObserver as unknown as typeof ResizeObserver
Element.prototype.getBoundingClientRect = function () {
  return { width: 1000, height: 800, top: 0, left: 0, right: 1000, bottom: 800, x: 0, y: 0, toJSON: () => ({}) }
}
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 800 })
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 1000 })
// jsdom has no layout, so offsetParent is always null. Fluent's focus manager
// (tabster) takes that for display:none: it finds nothing focusable in a dialog,
// focuses the dialog itself, and then marks the open dialog aria-hidden as an
// inactive modal. Tests that ran before its timer passed, and slow runners
// failed (#114). An element in the page has a parent, as in a browser, unless
// it or an ancestor is display:none, so hiding with CSS still counts.
Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
  configurable: true,
  get(this: HTMLElement) {
    if (!this.isConnected) {
      return null
    }
    for (let element: Element | null = this; element; element = element.parentElement) {
      if (getComputedStyle(element).display === 'none') {
        return null
      }
    }
    return this.parentElement
  },
})

// The message editor (ProseMirror) measures the selection to scroll it into view.
const NO_RECTS = { length: 0, item: () => null, [Symbol.iterator]: function* () {} }
Element.prototype.getClientRects = () => NO_RECTS as unknown as DOMRectList
Range.prototype.getClientRects = () => NO_RECTS as unknown as DOMRectList
Range.prototype.getBoundingClientRect = Element.prototype.getBoundingClientRect
document.elementFromPoint ??= () => null
// Nothing to scroll without layout.
Element.prototype.scrollIntoView ??= () => {}
