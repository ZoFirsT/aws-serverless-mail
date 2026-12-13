/** Project-wide constants and validated CDK context. */

export const PROJECT_NAME = 'aws-serverless-mail';
/** SES email receiving is not available in ap-southeast-7 (Thailand); see ADR-003. */
export const REGION = 'ap-southeast-1';
export const DEFAULT_GITHUB_REPOSITORY = 'ZoFirsT/aws-serverless-mail';
export const DEFAULT_MONTHLY_BUDGET_USD = 10;
const MAX_MONTHLY_BUDGET_USD = 10_000;

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
const GITHUB_REPOSITORY_PATTERN = /^[A-Za-z0-9-]+\/[A-Za-z0-9._-]+$/;
const GITHUB_OIDC_PROVIDER_ARN_PATTERN =
  /^arn:aws[a-z-]*:iam::\d{12}:oidc-provider\/token\.actions\.githubusercontent\.com$/;

export interface AppConfig {
  /** Receives budget alerts. Passed at deploy time, never committed. */
  readonly alertEmail: string;
  readonly monthlyBudgetUsd: number;
  /** "owner/name" of the GitHub repository allowed to deploy. */
  readonly githubRepository: string;
  /** Set when the account already has a GitHub OIDC provider (only one is allowed per URL). */
  readonly existingGithubOidcProviderArn: string | undefined;
}

/** Reads one CDK context value, e.g. `(key) => app.node.tryGetContext(key)`. */
export type ContextReader = (key: string) => unknown;

export function isGithubRepository(value: string): boolean {
  return GITHUB_REPOSITORY_PATTERN.test(value);
}

/** Validates CDK context and fails fast with a message that says how to fix it. */
export function parseConfig(read: ContextReader): AppConfig {
  return Object.freeze({
    alertEmail: parseAlertEmail(read('alertEmail')),
    monthlyBudgetUsd: parseBudget(read('monthlyBudgetUsd')),
    githubRepository: parseRepository(read('githubRepository')),
    existingGithubOidcProviderArn: parseProviderArn(read('githubOidcProviderArn')),
  });
}

function parseAlertEmail(value: unknown): string {
  if (value === undefined || value === '') {
    throw new Error('Missing context "alertEmail". Pass -c alertEmail=you@example.com (do not commit it).');
  }
  if (typeof value !== 'string' || !EMAIL_PATTERN.test(value)) {
    throw new Error(`Context "alertEmail" is not a valid email address: ${String(value)}`);
  }
  return value;
}

function parseBudget(value: unknown): number {
  if (value === undefined) {
    return DEFAULT_MONTHLY_BUDGET_USD;
  }
  const amount = Number(value);
  if (!Number.isFinite(amount) || amount <= 0 || amount > MAX_MONTHLY_BUDGET_USD) {
    throw new Error(
      `Context "monthlyBudgetUsd" must be a number between 0 and ${MAX_MONTHLY_BUDGET_USD}: ${String(value)}`,
    );
  }
  return amount;
}

function parseRepository(value: unknown): string {
  if (value === undefined) {
    return DEFAULT_GITHUB_REPOSITORY;
  }
  if (typeof value !== 'string' || !isGithubRepository(value)) {
    throw new Error(`Context "githubRepository" must look like "owner/name": ${String(value)}`);
  }
  return value;
}

function parseProviderArn(value: unknown): string | undefined {
  if (value === undefined || value === '') {
    return undefined;
  }
  if (typeof value !== 'string' || !GITHUB_OIDC_PROVIDER_ARN_PATTERN.test(value)) {
    throw new Error(`Context "githubOidcProviderArn" is not a GitHub Actions OIDC provider ARN: ${String(value)}`);
  }
  return value;
}
