import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { StatusIndicator } from './StatusIndicator'

describe('StatusIndicator', () => {
  it('says the state in words, with an icon that screen readers skip', () => {
    render(<StatusIndicator color="success">Active</StatusIndicator>)

    const word = screen.getByText('Active')
    expect(word.querySelector('svg')?.closest('[aria-hidden="true"]')).not.toBeNull()
    expect(word).toHaveTextContent(/^Active$/)
  })

  it('gives each kind of state its own icon, so colour is not the only sign', () => {
    const drawings = (['success', 'danger', 'warning', 'severe', 'brand', 'subtle'] as const).map((color) => {
      const { container, unmount } = render(<StatusIndicator color={color}>State</StatusIndicator>)
      const drawing = container.querySelector('svg')?.innerHTML
      unmount()
      return drawing
    })

    expect(new Set(drawings).size).toBe(drawings.length)
  })

  it('shows a state it was given no colour for as one that is waiting', () => {
    const { container: plain } = render(<StatusIndicator>Not checked</StatusIndicator>)
    const { container: subtle } = render(<StatusIndicator color="subtle">Not checked</StatusIndicator>)

    expect(plain.querySelector('svg')?.innerHTML).toBe(subtle.querySelector('svg')?.innerHTML)
  })
})
