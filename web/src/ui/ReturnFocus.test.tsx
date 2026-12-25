import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode, useEffect, useRef, useState } from 'react'
import { describe, expect, it } from 'vitest'
import { ReturnFocus } from './ReturnFocus'

/** A dialog that takes focus as Fluent's does: in an effect, after ReturnFocus noted where it was. */
function FakeDialog({ label, next }: { readonly label: string; readonly next: () => void }) {
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => button.current?.focus(), [])
  return (
    <div role="dialog" aria-label={label}>
      <ReturnFocus fallbackId="missing fallback" />
      <button ref={button} onClick={next}>
        Leave {label}
      </button>
    </div>
  )
}

/** A button that opens the dialogs one after the other, then no dialog. */
function Page({ dialogs, keepOpener = true }: { readonly dialogs: readonly string[]; readonly keepOpener?: boolean }) {
  const [step, setStep] = useState(-1)
  const label = dialogs[step]
  return (
    <>
      {(keepOpener || step === -1) && <button onClick={() => setStep(0)}>Open</button>}
      <button id="fallback">Fallback</button>
      {label && <FakeDialog key={label} label={label} next={() => setStep(step + 1)} />}
    </>
  )
}

const press = (name: string) => userEvent.click(screen.getByRole('button', { name }))

describe('ReturnFocus', () => {
  it.each([
    ['in development, where effects run twice', true],
    ['in production', false],
  ])('gives focus back to what opened the dialog, %s', async (_, strict) => {
    const page = <Page dialogs={['first']} />
    render(strict ? <StrictMode>{page}</StrictMode> : page)

    await press('Open')
    await press('Leave first')

    expect(screen.getByRole('button', { name: 'Open' })).toHaveFocus()
  })

  it('goes to the first fallback there is, when the opener is gone', async () => {
    render(<Page dialogs={['first']} keepOpener={false} />)

    await press('Open')
    await press('Leave first')

    expect(screen.getByRole('button', { name: 'Fallback' })).toHaveFocus()
  })

  it('leaves focus in a dialog that opened in place of the closed one', async () => {
    render(<Page dialogs={['first', 'second']} />)

    await press('Open')
    await press('Leave first')

    expect(screen.getByRole('button', { name: 'Leave second' })).toHaveFocus()
  })

  it('gives focus to the dialog around the opener, when the opener is disabled by then', async () => {
    function Form() {
      const [asking, setAsking] = useState(false)
      const [saving, setSaving] = useState(false)
      const confirm = () => {
        setSaving(true)
        setAsking(false)
      }
      return (
        <div role="dialog" aria-label="form" tabIndex={-1}>
          <button disabled={saving} onClick={() => setAsking(true)}>
            Save
          </button>
          {asking && <FakeDialog label="question" next={confirm} />}
        </div>
      )
    }
    render(<Form />)

    await press('Save')
    await press('Leave question')

    expect(screen.getByRole('dialog', { name: 'form' })).toHaveFocus()
  })
})
