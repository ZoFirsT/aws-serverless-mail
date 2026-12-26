import { TableBody, TableCell, TableRow } from '@fluentui/react-components'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { fakeScreen } from '../test/fakes'
import { WideTable } from './WideTable'

const table = () =>
  render(
    <WideTable aria-label="Audit log">
      <TableBody>
        <TableRow>
          <TableCell>Only text</TableCell>
        </TableRow>
      </TableBody>
    </WideTable>,
  )

afterEach(() => vi.unstubAllGlobals())

describe('WideTable', () => {
  it('stacks into a list on a narrow screen, so that nothing is off to the side', () => {
    fakeScreen({ narrow: true })
    table()

    // Fluent's ARIA table: CSS may lay its rows out as cards without losing what they are.
    expect(screen.getByRole('table', { name: 'Audit log' }).tagName).toBe('DIV')
    expect(screen.getByRole('cell', { name: 'Only text' })).toBeInTheDocument()
    expect(screen.queryByRole('region')).not.toBeInTheDocument()
  })

  it('is an ordinary table on a wide screen', () => {
    fakeScreen({ narrow: false })
    table()

    expect(screen.getByRole('table', { name: 'Audit log' }).tagName).toBe('TABLE')
  })
})
