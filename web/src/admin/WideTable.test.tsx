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
  it('can be scrolled from the keyboard on a narrow screen, where it is wider than the page', () => {
    fakeScreen({ narrow: true })
    table()

    expect(screen.getByRole('region', { name: 'Audit log' })).toHaveAttribute('tabindex', '0')
    expect(screen.getByRole('table', { name: 'Audit log' })).toBeInTheDocument()
  })

  it('adds no tab stop on a wide screen', () => {
    fakeScreen({ narrow: false })
    table()

    expect(screen.queryByRole('region')).not.toBeInTheDocument()
  })
})
