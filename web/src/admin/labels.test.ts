import { describe, expect, it } from 'vitest'
import { ApiError } from '../api/client'
import { th } from '../i18n/messages'
import { formatUsage } from './format'
import { adminErrorMessage, purposeLabel, roleLabel, statusLabel, typeLabel } from './labels'
import { parseTargets } from './rules'

const GIB = 1024 ** 3

describe('admin words in Thai', () => {
  it('labels statuses, roles, types and DNS purposes, keeping unknown values as they are', () => {
    expect(statusLabel('PENDING_DNS', th.admin)).toEqual({ text: 'รอตั้งค่า DNS', color: 'warning' })
    expect(statusLabel('NEW_STATE', th.admin)).toEqual({ text: 'NEW_STATE', color: 'subtle' })
    expect(roleLabel('DOMAIN_ADMIN', th.admin)).toBe('ผู้ดูแลโดเมน')
    expect(roleLabel('OWNER', th.admin)).toBe('OWNER')
    expect(typeLabel({ name: 'b.example', status: 'ACTIVE', type: 'ALIAS', aliasOf: 'a.example' }, th.admin)).toBe('ชื่อแฝงของ a.example')
    expect(purposeLabel('dkim', th.admin)).toBe('ลงลายมือชื่อเมลขาออก (DKIM)')
    expect(purposeLabel('other', th.admin)).toBe('other')
  })

  it('explains an expected 5xx in Thai', () => {
    const error = new ApiError(502, 'invite_failed', 'upstream')

    expect(adminErrorMessage(error, th.admin)).toBe('สร้างกล่องจดหมายแล้ว แต่สร้างบัญชีเข้าสู่ระบบไม่สำเร็จ กด "เชิญ" เพื่อลองอีกครั้ง')
  })

  it('words usage and alias checks in Thai', () => {
    expect(formatUsage(GIB, 0, th.admin)).toBe('1 GiB (ไม่จำกัด)')
    expect(formatUsage(GIB, 5 * GIB, th.admin)).toBe('1 GiB จาก 5 GiB')
    expect(parseTargets('', 'example.net', false, th.admin)).toEqual({ error: 'ใส่ที่อยู่อย่างน้อยหนึ่งที่' })
    expect(parseTargets('x@other.example', 'example.net', false, th.admin)).toEqual({
      error: 'เฉพาะผู้ดูแลระบบสูงสุดเท่านั้นที่ส่งต่อไปโดเมนอื่นได้: x@other.example',
    })
  })
})
