/** Twelve letters and digits, as the platform writes them; U is in none (backend/internal/onetimecode). */
const CODE = /^[0-9A-TV-Z]{12}$/

/** Room for a code, its dashes and some stray spaces. */
export const CODE_INPUT_LENGTH = 24

/** The code someone typed or pasted, in any case and with any spaces and dashes; undefined if it is not one. */
export function readCode(typed: string): string | undefined {
  const code = typed.replace(/[\s-]/g, '').toUpperCase()
  return CODE.test(code) ? code : undefined
}
