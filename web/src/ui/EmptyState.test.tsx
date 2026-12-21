import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { EmptyState } from './EmptyState'

describe('EmptyState', () => {
  it('says what is missing, under an icon that screen readers skip', () => {
    render(<EmptyState icon={<svg data-testid="icon" />}>No messages in this folder.</EmptyState>)

    expect(screen.getByText('No messages in this folder.')).toBeInTheDocument()
    expect(screen.getByTestId('icon').closest('[aria-hidden="true"]')).not.toBeNull()
  })

  it('offers what the reader can do next', () => {
    render(<EmptyState actions={<button type="button">Search older mail</button>}>Nothing found so far.</EmptyState>)

    expect(screen.getByRole('button', { name: 'Search older mail' })).toBeInTheDocument()
  })

  it('can take focus where a list that emptied hands it over', () => {
    render(
      <EmptyState id="message-list" tabIndex={-1}>
        No messages in this folder.
      </EmptyState>,
    )

    const place = document.getElementById('message-list')
    place?.focus()

    expect(place).toHaveFocus()
    expect(place).toHaveTextContent('No messages in this folder.')
  })

  it('announces itself when it is the answer to something the reader asked', () => {
    render(<EmptyState role="status">No messages in Inbox match.</EmptyState>)

    expect(screen.getByRole('status')).toHaveTextContent('No messages in Inbox match.')
  })
})
