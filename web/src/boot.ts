import { createApiClient, type ApiClient } from './api/client'
import { createAmplifyAuth } from './auth/amplifyAuth'
import type { AuthService } from './auth/types'
import { loadConfig } from './config'

export interface Services {
  readonly auth: AuthService
  readonly api: ApiClient
}

/** Reads the deployment's settings and wires Cognito to the API client. */
export async function boot(): Promise<Services> {
  const auth = createAmplifyAuth(await loadConfig())
  return { auth, api: createApiClient(() => auth.getAccessToken()) }
}
