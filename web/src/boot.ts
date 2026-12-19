import { createApiClient, type ApiClient } from './api/client'
import { createAmplifyAuth } from './auth/amplifyAuth'
import { type PasswordRecovery, passwordRecovery } from './auth/recovery'
import type { AuthService } from './auth/types'
import { loadConfig } from './config'

export interface Services {
  readonly auth: AuthService
  readonly api: ApiClient
  /** Unset where the platform has no password recovery. */
  readonly recovery?: PasswordRecovery
}

/** Reads the deployment's settings and wires Cognito to the API client. */
export async function boot(): Promise<Services> {
  const config = await loadConfig()
  const auth = createAmplifyAuth(config)
  return {
    auth,
    api: createApiClient(() => auth.getAccessToken()),
    recovery: config.passwordRecovery ? passwordRecovery : undefined,
  }
}
