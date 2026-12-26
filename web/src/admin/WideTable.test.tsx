import { TableBody, TableCell, TableRow } from '@fluentui/react-components'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { fakeScreen } from '../test/fakes'
import { DnsTable } from './DnsTable'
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

  it('keeps every cell of a stacked row, so that each stays under its own column', () => {
    fakeScreen({ narrow: true })
    render(
      <DnsTable
        label="Records"
        records={[{ type: 'TXT', name: 'example.net', value: 'v=spf1 -all', purpose: 'spf' }]}
        copied={undefined}
        copy={async () => undefined}
      />,
    )

    // A screen reader matches cells to columns by their place: none may be left out.
    expect(screen.getAllByRole('cell')).toHaveLength(screen.getAllByRole('columnheader').length)
  })

  it('is an ordinary table on a wide screen', () => {
    fakeScreen({ narrow: false })
    table()

    expect(screen.getByRole('table', { name: 'Audit log' }).tagName).toBe('TABLE')
  })
})
