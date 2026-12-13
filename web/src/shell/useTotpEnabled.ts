import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { AuthService } from '../auth/types'

const MFA_QUERY_KEY = ['mfa'] as const

/** Whether the signed-in user has TOTP on; shared by the security panel and the admin reminder. */
export function useTotpEnabled(auth: AuthService, enabled = true) {
  return useQuery({ queryKey: MFA_QUERY_KEY, queryFn: () => auth.isTotpEnabled(), enabled })
}

/** Re-reads the TOTP state after it changes. */
export function useRefreshTotpEnabled(): () => Promise<void> {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: MFA_QUERY_KEY })
}
