/** Project-wide constants and validated CDK context. */

export const PROJECT_NAME = 'aws-serverless-mail';
/** SES email receiving is not available in ap-southeast-7 (Thailand); see ADR-003. */
export const REGION = 'ap-southeast-1';
/**
 * Prefix of the GitHub Actions OIDC `sub` claim for this repository. GitHub's
 * immutable subject format adds the owner and repository IDs. Read it with:
 * gh api repos/OWNER/REPO/actions/oidc/customization/sub --jq .sub_claim_prefix
 */
export const DEFAULT_GITHUB_SUBJECT_PREFIX = 'repo:ZoFirsT@93702985/aws-serverless-mail@1494556135';
export const DEFAULT_MONTHLY_BUDGET_USD = 10;
const MAX_MONTHLY_BUDGET_USD = 10_000;

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
/** `repo:owner/name`, or the immutable `repo:owner@id/name@id`. */
const GITHUB_SUBJECT_PREFIX_PATTERN = /^repo:[A-Za-z0-9-]+(@\d+)?\/[A-Za-z0-9._-]+(@\d+)?$/;
const IDENTITY_CENTER_INSTANCE_ARN_PATTERN = /^arn:aws[a-z-]*:sso:::instance\/(sso)?ins-[a-zA-Z0-9-.]{16}$/;
const IDENTITY_STORE_ID_PATTERN = /^(d-[0-9a-f]{10}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/;
/** A hostname with at least two labels; no scheme, port, path or wildcard. */
const HOSTNAME_PATTERN = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
/** CloudFront only takes ACM certificates from us-east-1. */
const CLOUDFRONT_CERTIFICATE_ARN_PATTERN = /^arn:aws:acm:us-east-1:\d{12}:certificate\/[0-9a-f-]{36}$/;
const GITHUB_OIDC_PROVIDER_ARN_PATTERN =
  /^arn:aws[a-z-]*:iam::\d{12}:oidc-provider\/token\.actions\.githubusercontent\.com$/;

export interface IdentityCenterConfig {
  readonly instanceArn: string;
  readonly identityStoreId: string;
}

/** The webmail's own hostname (ADR-013: kept out of the repo) and its certificate. */
export interface WebConfig {
  readonly domain: string;
  readonly certificateArn: string;
}

export interface AppConfig {
  /** Receives budget alerts. Passed at deploy time, never committed. */
  readonly alertEmail: string;
  readonly monthlyBudgetUsd: number;
  /** OIDC `sub` prefix of the GitHub repository allowed to deploy. */
  readonly githubSubjectPrefix: string;
  /** Set when the account already has a GitHub OIDC provider (only one is allowed per URL). */
  readonly existingGithubOidcProviderArn: string | undefined;
  /** Set once the organization instance of IAM Identity Center exists (ADR-014). */
  readonly identityCenter: IdentityCenterConfig | undefined;
  /** Sender of Cognito invitations, on an SES-verified domain. Unset: the Cognito default sender. */
  readonly authMailFrom: string | undefined;
  /** Unset: the webmail is served on its CloudFront domain only. */
  readonly web: WebConfig | undefined;
  /** Adds MailCdkGuard (#35), deployed by hand with admin credentials: `-c cdkGuard=true`. */
  readonly cdkGuard: boolean;
  /** Adds MailAudit (the CloudTrail trail), deployed by hand with admin credentials: `-c audit=true`. */
  readonly audit: boolean;
}

/** Reads one CDK context value, e.g. `(key) => app.node.tryGetContext(key)`. */
export type ContextReader = (key: string) => unknown;

export function isGithubSubjectPrefix(value: string): boolean {
  return GITHUB_SUBJECT_PREFIX_PATTERN.test(value);
}

export function isIdentityCenterInstanceArn(value: string): boolean {
  return IDENTITY_CENTER_INSTANCE_ARN_PATTERN.test(value);
}

export function isIdentityStoreId(value: string): boolean {
  return IDENTITY_STORE_ID_PATTERN.test(value);
}

/** Validates CDK context and fails fast with a message that says how to fix it. */
export function parseConfig(read: ContextReader): AppConfig {
  return Object.freeze({
    alertEmail: parseAlertEmail(read('alertEmail')),
    monthlyBudgetUsd: parseBudget(read('monthlyBudgetUsd')),
    githubSubjectPrefix: parseSubjectPrefix(read('githubSubjectPrefix')),
    existingGithubOidcProviderArn: parseProviderArn(read('githubOidcProviderArn')),
    identityCenter: parseIdentityCenter(read('identityCenterInstanceArn'), read('identityStoreId')),
    authMailFrom: parseAuthMailFrom(read('authMailFrom')),
    web: parseWeb(read('webDomain'), read('webCertificateArn')),
    cdkGuard: read('cdkGuard') === true || read('cdkGuard') === 'true',
    audit: read('audit') === true || read('audit') === 'true',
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

/** Empty counts as not set, so an unset CI secret falls back to the Cognito sender. */
function parseAuthMailFrom(value: unknown): string | undefined {
  if (value === undefined || value === '') {
    return undefined;
  }
  if (typeof value !== 'string' || !EMAIL_PATTERN.test(value)) {
    throw new Error('Context "authMailFrom" is not a valid email address.');
  }
  return value.toLowerCase();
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

function parseSubjectPrefix(value: unknown): string {
  if (value === undefined) {
    return DEFAULT_GITHUB_SUBJECT_PREFIX;
  }
  if (typeof value !== 'string' || !isGithubSubjectPrefix(value)) {
    throw new Error(
      `Context "githubSubjectPrefix" must look like "repo:owner@id/name@id" or "repo:owner/name": ${String(value)}`,
    );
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

/** Both values or neither; empty strings (unset CI variables) count as not set. */
function parseIdentityCenter(instanceArn: unknown, identityStoreId: unknown): IdentityCenterConfig | undefined {
  const isUnset = (value: unknown): boolean => value === undefined || value === '';
  if (isUnset(instanceArn) && isUnset(identityStoreId)) {
    return undefined;
  }
  if (isUnset(instanceArn) || isUnset(identityStoreId)) {
    throw new Error('Context "identityCenterInstanceArn" and "identityStoreId" must be set together (identityCenter).');
  }
  if (typeof instanceArn !== 'string' || !isIdentityCenterInstanceArn(instanceArn)) {
    throw new Error(`Context "identityCenterInstanceArn" is not an Identity Center instance ARN: ${String(instanceArn)}`);
  }
  if (typeof identityStoreId !== 'string' || !isIdentityStoreId(identityStoreId)) {
    throw new Error(`Context "identityStoreId" is not an Identity Center directory ID: ${String(identityStoreId)}`);
  }
  return Object.freeze({ instanceArn, identityStoreId });
}

/** Both values or neither; empty strings (unset CI secrets) count as not set. */
function parseWeb(domain: unknown, certificateArn: unknown): WebConfig | undefined {
  const isUnset = (value: unknown): boolean => value === undefined || value === '';
  if (isUnset(domain) && isUnset(certificateArn)) {
    return undefined;
  }
  if (isUnset(domain) || isUnset(certificateArn)) {
    throw new Error('Context "webDomain" and "webCertificateArn" must be set together.');
  }
  const host = typeof domain === 'string' ? domain.toLowerCase() : '';
  if (!HOSTNAME_PATTERN.test(host)) {
    throw new Error('Context "webDomain" must be a hostname such as webmail.example.net.');
  }
  if (typeof certificateArn !== 'string' || !CLOUDFRONT_CERTIFICATE_ARN_PATTERN.test(certificateArn)) {
    throw new Error('Context "webCertificateArn" must be an ACM certificate ARN in us-east-1 (CloudFront needs that region).');
  }
  return Object.freeze({ domain: host, certificateArn });
}
