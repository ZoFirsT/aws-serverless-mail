import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { AuthService } from '../auth/types'

const MFA_QUERY_KEY = ['mfa'] as const

/** Whether the signed-in user has TOTP on; shared by the security panel and the admin reminder. */
export function useTotpEnabled(auth: AuthService, enabled = true) {
  return useQuery({ queryKey: MFA_QUERY_KEY, queryFn: () => auth.isTotpEnabled(), enabled })
}

/** Records a state just read from Cognito, so the panel does not flicker back to "off". */
export function useSetTotpEnabled(): (on: boolean) => void {
  const queryClient = useQueryClient()
  return (on) => queryClient.setQueryData(MFA_QUERY_KEY, on)
}
