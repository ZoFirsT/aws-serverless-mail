package api

import (
	"fmt"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onetimecode"
)

// letter is one message of password recovery, in English and Thai: nobody
// knows which language someone who cannot sign in reads.
type letter struct{ subject, text string }

// confirmLetter carries the code that confirms a recovery address, to that address.
func confirmLetter(account, code string) letter {
	code = onetimecode.Format(code)
	return letter{
		subject: "Confirm your recovery address / ยืนยันอีเมลสำรอง",
		text: fmt.Sprintf("%s asked to use this address to recover a forgotten password.\n\n"+
			"To confirm, enter this code in the mail settings: %s\n\n"+
			"It is good for an hour. If you did not expect this, ignore this message.\n\n"+
			"---\n\n"+
			"%s ขอใช้ที่อยู่นี้เป็นอีเมลสำรองสำหรับกู้คืนรหัสผ่าน\n\n"+
			"ถ้าต้องการยืนยัน ให้กรอกรหัสนี้ในหน้าตั้งค่าเมล: %s\n\n"+
			"รหัสใช้ได้ 1 ชั่วโมง ถ้าคุณไม่ได้ขอ ไม่ต้องทำอะไร\n", account, code, account, code),
	}
}

// resetLetter carries the code for a forgotten password, to the recovery address.
func resetLetter(account, code string) letter {
	code = onetimecode.Format(code)
	return letter{
		subject: "Your password reset code / รหัสสำหรับตั้งรหัสผ่านใหม่",
		text: fmt.Sprintf("Someone asked to reset the password of %s.\n\n"+
			"To choose a new password, enter this code on the sign-in page: %s\n\n"+
			"It is good for an hour. Never give it to anyone. If you did not ask for it, ignore this message: the password stays as it is.\n\n"+
			"---\n\n"+
			"มีคนขอตั้งรหัสผ่านใหม่ของ %s\n\n"+
			"ถ้าต้องการตั้งรหัสผ่านใหม่ ให้กรอกรหัสนี้ในหน้า sign in: %s\n\n"+
			"รหัสใช้ได้ 1 ชั่วโมง อย่าให้รหัสนี้กับใคร ถ้าคุณไม่ได้ขอ ไม่ต้องทำอะไร รหัสผ่านจะยังเหมือนเดิม\n", account, code, account, code),
	}
}

// resetDoneLetter tells the mailbox that its password was reset.
func resetDoneLetter(account string) letter {
	return letter{
		subject: "Your password was reset / รหัสผ่านของคุณถูกตั้งใหม่",
		text: fmt.Sprintf("The password of %s was reset with a code sent to its recovery address, and every device was signed out.\n\n"+
			"If this was not you, tell the person who manages your mail domain now.\n\n"+
			"---\n\n"+
			"รหัสผ่านของ %s ถูกตั้งใหม่ด้วยรหัสที่ส่งไปยังอีเมลสำรอง และทุกอุปกรณ์ถูก sign out แล้ว\n\n"+
			"ถ้าไม่ใช่คุณ ให้แจ้งผู้ดูแลโดเมนอีเมลของคุณทันที\n", account, account),
	}
}

// recoverySetLetter tells the mailbox where its password can now be recovered.
func recoverySetLetter(account, address string) letter {
	return letter{
		subject: "Your recovery address was set / ตั้งอีเมลสำรองแล้ว",
		text: fmt.Sprintf("A forgotten password of %s can now be reset with a code sent to %s.\n\n"+
			"If this was not you, remove the address in the mail settings, and tell the person who manages your mail domain.\n\n"+
			"---\n\n"+
			"จากนี้ถ้าลืมรหัสผ่านของ %s จะตั้งใหม่ได้ด้วยรหัสที่ส่งไปที่ %s\n\n"+
			"ถ้าไม่ใช่คุณ ให้ลบที่อยู่นี้ในหน้าตั้งค่าเมล แล้วแจ้งผู้ดูแลโดเมนอีเมลของคุณ\n", account, address, account, address),
	}
}

// recoveryEndedLetter tells an address, or the mailbox itself, that the
// address it had no longer recovers the password. It does not name a new one.
func recoveryEndedLetter(account string) letter {
	return letter{
		subject: "Your recovery address was removed / นำอีเมลสำรองออกแล้ว",
		text: fmt.Sprintf("The recovery address of %s was removed or replaced, so the old one no longer receives codes to reset the password.\n\n"+
			"If this was not you, tell the person who manages your mail domain now.\n\n"+
			"---\n\n"+
			"อีเมลสำรองของ %s ถูกลบหรือเปลี่ยนแล้ว ที่อยู่เดิมจะไม่ได้รับรหัสสำหรับตั้งรหัสผ่านใหม่อีก\n\n"+
			"ถ้าไม่ใช่คุณ ให้แจ้งผู้ดูแลโดเมนอีเมลของคุณทันที\n", account, account),
	}
}
