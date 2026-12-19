/** Where users sign in. */
export interface CognitoConfig {
  readonly region: string
  readonly userPoolId: string
  readonly userPoolClientId: string
}

/** Public settings that MailWeb publishes as /config.json at deploy time. */
export interface AppConfig extends CognitoConfig {
  /** Whether the API has the password recovery routes (infra/lib/recovery.ts). */
  readonly passwordRecovery: boolean
}

const CONFIG_PATH = '/config.json'
const REGION_PATTERN = /^[a-z]{2}(-[a-z]+)+-\d$/

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0
}

function parseConfig(value: unknown): AppConfig {
  const candidate = (typeof value === 'object' && value !== null && !Array.isArray(value) ? value : {}) as Record<
    string,
    unknown
  >
  const { region, userPoolId, userPoolClientId, passwordRecovery } = candidate
  if (
    !isNonEmptyString(region) ||
    !REGION_PATTERN.test(region) ||
    !isNonEmptyString(userPoolId) ||
    !userPoolId.startsWith(`${region}_`) ||
    !isNonEmptyString(userPoolClientId)
  ) {
    throw new Error(`${CONFIG_PATH} is missing region, userPoolId or userPoolClientId`)
  }
  return Object.freeze({ region, userPoolId, userPoolClientId, passwordRecovery: passwordRecovery === true })
}

/** Reads the deployment's settings; the file is never cached, so a redeploy takes effect at once. */
export async function loadConfig(): Promise<AppConfig> {
  const response = await fetch(CONFIG_PATH, { cache: 'no-store' })
  if (!response.ok) {
    throw new Error(`Could not load ${CONFIG_PATH}: HTTP ${response.status}`)
  }
  return parseConfig(await response.json().catch(() => undefined))
}
