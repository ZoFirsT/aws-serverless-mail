import { describe, expect, it } from 'vitest'
import { newestFirst } from './listOrder'

const at = (uid: number, internalDate: string) => ({ uid, internalDate })

describe('newestFirst', () => {
  it('orders by date, whatever the time zone it is written in', () => {
    const early = at(9, '2026-12-13T09:00:00+07:00')
    const late = at(1, '2026-12-13T03:00:00Z')

    expect(newestFirst([early, late])).toEqual([late, early])
  })

  it('puts the one that came into the folder last first when the dates are the same', () => {
    const date = '2026-12-13T09:00:00Z'

    expect(newestFirst([at(1, date), at(3, date), at(2, date)]).map((m) => m.uid)).toEqual([3, 2, 1])
  })

  it('puts a message without a readable date last, and leaves the list it was given alone', () => {
    const given = [at(5, ''), at(1, '2026-12-13T09:00:00Z')]

    expect(newestFirst(given).map((m) => m.uid)).toEqual([1, 5])
    expect(given.map((m) => m.uid)).toEqual([5, 1])
  })
})
