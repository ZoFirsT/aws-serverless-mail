import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { focusMessageList, MESSAGE_LIST_ID } from './listFocus'

describe('focusMessageList', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    document.body.innerHTML = `
      <ul id="${MESSAGE_LIST_ID}" tabindex="-1"></ul>
      <button id="toolbar">Delete</button>
      <div role="dialog"><input id="subject" /></div>
      <div role="alertdialog"><button id="cancel">Cancel</button></div>`
  })
  afterEach(() => {
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('moves focus to the message list once the current event is over', () => {
    document.getElementById('toolbar')?.focus()

    focusMessageList()
    expect(document.getElementById('toolbar')).toHaveFocus()
    vi.runAllTimers()

    expect(document.getElementById(MESSAGE_LIST_ID)).toHaveFocus()
  })

  it.each(['subject', 'cancel'])('leaves focus in a dialog that took it meanwhile (#%s)', (id) => {
    focusMessageList()
    // Edit draft closes the message and opens the draft in Compose at once.
    document.getElementById(id)?.focus()
    vi.runAllTimers()

    expect(document.getElementById(id)).toHaveFocus()
  })
})
