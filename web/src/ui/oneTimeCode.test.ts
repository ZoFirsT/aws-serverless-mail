import { describe, expect, it } from 'vitest'
import { readCode } from './oneTimeCode'

describe('readCode', () => {
  it('reads a code however it was typed', () => {
    for (const typed of ['01AB-CD23-WXYZ', ' 01ab cd23 wxyz ', '01abcd23wxyz']) {
      expect(readCode(typed)).toBe('01ABCD23WXYZ')
    }
  })

  it('refuses what cannot be a code', () => {
    for (const typed of ['', '12345678', '01AB-CD23-WXY', '01AB-CD23-WXYZ0', '01AB-CD23-WXYU', '01AB_CD23_WXYZ']) {
      expect(readCode(typed)).toBeUndefined()
    }
  })
})
