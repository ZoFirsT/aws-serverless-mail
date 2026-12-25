/**
 * What the app says when something fails, by the code the API or the client
 * gives. The API's own text is English, so it only shows as a detail, for the
 * codes that cover many mistakes (`detailed`). errorWords.test.ts checks that
 * every code the API can answer with has its words here.
 */
export const enErrors = {
  unknown: 'Something went wrong. Try again.',
  /** A refusal this version of the app does not know, with what the API said. */
  other: (detail: string) => `This could not be done: ${detail}.`,
  codes: {
    // The client's own: no answer came back, or one from in front of the API.
    unreachable: 'Could not reach the mail service. Check your connection.',
    unreachable_write: 'Could not reach the mail service, so the change may or may not have been made. Reload before trying again.',
    throttled: 'Too many requests right now. Wait a minute, then try again.',

    unavailable: 'The mail service is not available. Try again later.',
    internal: 'Something went wrong in the mail service. Try again later.',
    unauthorized: 'Sign in again.',
    account_inactive: 'This account is suspended or not set up yet. Ask your administrator.',
    not_found: 'It is no longer there. It may have been moved, changed or deleted.',
    busy: 'Something else was changing this at the same time. Try again.',
    changed: 'Someone else changed this since you opened it. Reload and try again.',
    too_large: 'That is too much to send at once.',
    unsupported_media_type: 'The mail service did not understand the request. Reload the page.',

    sender_not_allowed: 'You cannot send from this address.',
    sending_paused:
      'Sending is paused for your domain, because too much of its mail bounced or was reported as spam. Ask your administrator.',
    domain_inactive: 'Your domain cannot send mail yet. Ask your administrator.',
    send_limit: 'You have reached the daily sending limit. Try again tomorrow.',
    in_progress: 'This message is still being sent. Wait a moment, then look in Sent.',
    key_reused: 'This message changed while it was being sent. Look in Sent, then send it as a new message.',
    attachment_gone: 'An attachment is no longer there. Attach it again.',
    cannot_extract: 'This attachment cannot be downloaded on its own. Download the original message instead.',
    mailbox_full: 'Your mailbox is full.',
    draft_replaced: 'This draft was changed in another window.',

    wrong_code: 'The code is wrong, used up or expired. Send a new one.',
    too_many: 'Too many codes today. Try again tomorrow.',
    not_an_address: 'Enter one email address.',
    address_hosted: 'This address is on this mail service. Ask your administrator for an alias instead.',
    recovery_hosted: 'This address is on this mail service too. Use one you can open when you cannot sign in here.',
    recovery_failed: 'The password could not be reset. Send a new code and try again.',

    push_failed: 'This browser could not turn notifications on. Check that its settings allow them, then try again.',
    push_not_supported: "Notifications do not work with this browser's push service. Try Chrome, Edge, Firefox or Safari.",
    too_many_devices: 'At most 10 devices can show your new mail. Remove one first.',

    rights_changed: 'Your admin rights changed. Sign in again.',
    address_taken: 'This address is already in use.',
    no_such_address: 'The catch-all must be a mailbox or alias that exists on the domain.',
    no_sign_in: 'This mailbox has no sign-in yet. Invite the user first.',
    has_sign_in: 'This mailbox already has a sign-in.',
    sign_in_taken: 'The sign-in belongs to another mailbox. The operator of this service must sort it out.',
    invite_failed: 'The mailbox exists, but its sign-in could not be created. Use Invite to try again.',
    signout_failed: 'The user is suspended, but their sessions could not be ended. Save again to finish.',
    mailbox_gone: 'This mailbox was already deleted.',
    reset_failed: 'The sign-in could not be reset completely. Use Reset sign-in on the mailbox to try again.',

    domain_exists: 'This domain is already here.',
    domain_in_use:
      'This domain still has mailboxes or aliases, or another domain is an alias of it. Only a domain without them can be deleted or become an alias.',
    bad_alias_target: 'The other domain must be here already, and not be an alias itself.',
    not_active: 'Only an active domain can be suspended.',
    not_failed: 'Only a domain whose setup failed can be checked again.',
    not_verified: 'SES has not verified the DKIM records yet. Publish the DNS records, then try again.',
    no_identity: 'The domain is not set up in SES yet. Set it up first.',
    identity_exists: 'SES already has an identity for this domain that this service did not create. The operator must sort it out.',
    identity_unsupported: "The domain's SES identity is set up in a way this service does not support. The operator must sort it out.",
    reserved: 'This name is the bounce domain of a domain that is already here.',
    identity_failed: "SES could not set up the domain's identity. Try again.",
    ses_unavailable: 'SES cannot be reached. Try again later.',
    check_failed: 'The DNS records could not be looked up. Try again in a minute.',
  },
  /** Codes for many different mistakes: the API's text says which. */
  detailed: {
    bad_request: (detail: string) => `This could not be done: ${detail}.`,
    invalid_message: (detail: string) => `The message cannot be used as it is: ${detail}.`,
    invalid_file: (detail: string) => `This file cannot be attached: ${detail}.`,
    forbidden: (detail: string) => `You may not do this: ${detail}.`,
    mailbox_in_use: (detail: string) => `This mailbox still gets mail from: ${detail}. Point that mail somewhere else first.`,
  },
}

export const thErrors: typeof enErrors = {
  unknown: 'เกิดข้อผิดพลาด ลองอีกครั้ง',
  other: (detail: string) => `ทำรายการไม่สำเร็จ (${detail})`,
  codes: {
    unreachable: 'ติดต่อระบบเมลไม่ได้ ตรวจสอบการเชื่อมต่ออินเทอร์เน็ต',
    unreachable_write: 'ติดต่อระบบเมลไม่ได้ จึงไม่แน่ใจว่าบันทึกไปแล้วหรือยัง โหลดหน้าใหม่ก่อนลองอีกครั้ง',
    throttled: 'ตอนนี้มีคำขอมากเกินไป รอสักครู่แล้วลองอีกครั้ง',

    unavailable: 'ระบบเมลไม่พร้อมใช้งานชั่วคราว ลองอีกครั้งภายหลัง',
    internal: 'ระบบเมลขัดข้อง ลองอีกครั้งภายหลัง',
    unauthorized: 'เข้าสู่ระบบอีกครั้ง',
    account_inactive: 'บัญชีนี้ถูกระงับหรือยังตั้งค่าไม่เสร็จ ติดต่อผู้ดูแล',
    not_found: 'ไม่พบรายการนี้แล้ว อาจถูกย้าย แก้ไข หรือลบไป',
    busy: 'มีการแก้ไขรายการนี้พร้อมกันอยู่ ลองอีกครั้ง',
    changed: 'มีคนแก้ไขรายการนี้หลังจากที่คุณเปิดไว้ โหลดหน้าใหม่แล้วลองอีกครั้ง',
    too_large: 'ข้อมูลที่ส่งมีขนาดใหญ่เกินไป',
    unsupported_media_type: 'ระบบเมลอ่านคำขอไม่ได้ โหลดหน้าใหม่แล้วลองอีกครั้ง',

    sender_not_allowed: 'คุณส่งเมลจากที่อยู่นี้ไม่ได้',
    sending_paused: 'โดเมนของคุณถูกพักการส่ง เพราะมีเมลตีกลับหรือถูกแจ้งว่าเป็นสแปมมากเกินไป ติดต่อผู้ดูแล',
    domain_inactive: 'โดเมนของคุณยังส่งเมลไม่ได้ ติดต่อผู้ดูแล',
    send_limit: 'ส่งครบจำนวนของวันนี้แล้ว ลองอีกครั้งพรุ่งนี้',
    in_progress: 'กำลังส่งเมลฉบับนี้อยู่ รอสักครู่แล้วดูในโฟลเดอร์ส่งแล้ว',
    key_reused: 'เมลฉบับนี้ถูกแก้ไขระหว่างส่ง ดูในโฟลเดอร์ส่งแล้วก่อน แล้วส่งเป็นเมลใหม่',
    attachment_gone: 'ไฟล์แนบบางไฟล์ไม่อยู่แล้ว แนบใหม่อีกครั้ง',
    cannot_extract: 'ดาวน์โหลดไฟล์แนบนี้แยกไม่ได้ ให้ดาวน์โหลดต้นฉบับของเมลแทน',
    mailbox_full: 'กล่องจดหมายของคุณเต็มแล้ว',
    draft_replaced: 'ฉบับร่างนี้ถูกแก้ไขจากอีกหน้าต่างหนึ่ง',

    wrong_code: 'รหัสไม่ถูกต้อง ใช้ไปแล้ว หรือหมดอายุ ส่งรหัสใหม่',
    too_many: 'ส่งรหัสเกินจำนวนของวันนี้แล้ว ลองอีกครั้งพรุ่งนี้',
    not_an_address: 'ใส่ที่อยู่อีเมลเพียงที่อยู่เดียว',
    address_hosted: 'ที่อยู่นี้อยู่ในระบบเมลนี้แล้ว ขอให้ผู้ดูแลสร้างชื่อแฝงแทน',
    recovery_hosted: 'ที่อยู่นี้อยู่ในระบบเมลนี้เหมือนกัน ใช้ที่อยู่อื่นที่ยังเปิดได้เมื่อเข้าสู่ระบบที่นี่ไม่ได้',
    recovery_failed: 'ตั้งรหัสผ่านใหม่ไม่สำเร็จ ส่งรหัสใหม่แล้วลองอีกครั้ง',

    push_failed: 'เบราว์เซอร์นี้เปิดการแจ้งเตือนไม่สำเร็จ ตรวจสอบว่าตั้งค่าให้แจ้งเตือนได้ แล้วลองอีกครั้ง',
    push_not_supported: 'ระบบแจ้งเตือนของเบราว์เซอร์นี้ใช้กับที่นี่ไม่ได้ ลองใช้ Chrome, Edge, Firefox หรือ Safari',
    too_many_devices: 'เปิดการแจ้งเตือนได้ไม่เกิน 10 อุปกรณ์ เอาออก 1 เครื่องก่อน',

    rights_changed: 'สิทธิ์ผู้ดูแลของคุณเปลี่ยนไปแล้ว เข้าสู่ระบบอีกครั้ง',
    address_taken: 'ที่อยู่นี้มีคนใช้แล้ว',
    no_such_address: 'ที่อยู่รับทั้งหมดต้องเป็นกล่องจดหมายหรือชื่อแฝงที่มีอยู่ในโดเมนนี้',
    no_sign_in: 'กล่องจดหมายนี้ยังไม่มีบัญชีเข้าสู่ระบบ เชิญผู้ใช้ก่อน',
    has_sign_in: 'กล่องจดหมายนี้มีบัญชีเข้าสู่ระบบแล้ว',
    sign_in_taken: 'บัญชีเข้าสู่ระบบนี้เป็นของกล่องจดหมายอื่น ต้องให้ผู้ดูแลเซิร์ฟเวอร์แก้ไข',
    invite_failed: 'สร้างกล่องจดหมายแล้ว แต่สร้างบัญชีเข้าสู่ระบบไม่สำเร็จ กด "เชิญ" เพื่อลองอีกครั้ง',
    signout_failed: 'ระงับผู้ใช้แล้ว แต่ยังออกจากระบบทุกเครื่องไม่สำเร็จ กดบันทึกอีกครั้งเพื่อให้เสร็จ',
    mailbox_gone: 'กล่องจดหมายนี้ถูกลบไปแล้ว',
    reset_failed: 'รีเซ็ตการเข้าสู่ระบบไม่ครบทุกขั้น กด "รีเซ็ตการเข้าสู่ระบบ" ของกล่องนั้นเพื่อลองอีกครั้ง',

    domain_exists: 'มีโดเมนนี้อยู่ในระบบแล้ว',
    domain_in_use: 'โดเมนนี้ยังมีกล่องจดหมายหรือชื่อแฝง หรือมีโดเมนอื่นเป็นโดเมนแฝงของโดเมนนี้อยู่ จึงลบหรือเปลี่ยนเป็นโดเมนแฝงไม่ได้',
    bad_alias_target: 'โดเมนปลายทางต้องอยู่ในระบบแล้ว และต้องไม่ใช่โดเมนแฝง',
    not_active: 'ระงับได้เฉพาะโดเมนที่ใช้งานอยู่',
    not_failed: 'สั่งตรวจใหม่ได้เฉพาะโดเมนที่ตั้งค่าไม่สำเร็จ',
    not_verified: 'SES ยังไม่ยืนยันรายการ DKIM เพิ่มรายการ DNS ให้ครบแล้วลองอีกครั้ง',
    no_identity: 'โดเมนนี้ยังไม่ได้ตั้งค่าใน SES ตั้งค่าก่อนแล้วลองอีกครั้ง',
    identity_exists: 'SES มี identity ของโดเมนนี้อยู่แล้วโดยระบบนี้ไม่ได้สร้าง ต้องให้ผู้ดูแลเซิร์ฟเวอร์แก้ไข',
    identity_unsupported: 'identity ของโดเมนนี้ใน SES ตั้งค่าในแบบที่ระบบไม่รองรับ ต้องให้ผู้ดูแลเซิร์ฟเวอร์แก้ไข',
    reserved: 'ชื่อนี้เป็นโดเมนรับเมลตีกลับของโดเมนที่อยู่ในระบบแล้ว',
    identity_failed: 'SES ตั้งค่า identity ของโดเมนไม่สำเร็จ ลองอีกครั้ง',
    ses_unavailable: 'ติดต่อ SES ไม่ได้ ลองอีกครั้งภายหลัง',
    check_failed: 'ตรวจ DNS ไม่สำเร็จ ลองอีกครั้งในอีกหนึ่งนาที',
  },
  detailed: {
    bad_request: (detail: string) => `ทำรายการไม่ได้ เพราะข้อมูลไม่ถูกต้อง (${detail})`,
    invalid_message: (detail: string) => `ใช้เมลฉบับนี้ไม่ได้ ตรวจผู้รับ หัวเรื่อง เนื้อหา และไฟล์แนบ (${detail})`,
    invalid_file: (detail: string) => `แนบไฟล์นี้ไม่ได้ ตรวจชื่อ ชนิด และขนาดของไฟล์ (${detail})`,
    forbidden: (detail: string) => `คุณไม่มีสิทธิ์ทำรายการนี้ (${detail})`,
    mailbox_in_use: (detail: string) => `ยังมีเมลส่งต่อมาที่กล่องนี้ เปลี่ยนให้ไปที่อื่นก่อนจึงจะลบได้ (${detail})`,
  },
}
