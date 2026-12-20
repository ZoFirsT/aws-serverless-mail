import { PROJECT_NAME } from './config';

/**
 * Physical names of operable resources. Each starts with the project name so
 * the operator permission set can reach it (ADR-014); a test enforces this (#36).
 */
export const TABLE_NAME = `${PROJECT_NAME}-data`;
export const RECEIPT_RULE_SET_NAME = `${PROJECT_NAME}-inbound`;
export const RECEIPT_RULE_NAME = `${PROJECT_NAME}-store`;
export const INBOUND_TOPIC_NAME = `${PROJECT_NAME}-inbound`;
export const INBOUND_QUEUE_NAME = `${PROJECT_NAME}-inbound`;
export const INBOUND_DLQ_NAME = `${PROJECT_NAME}-inbound-dlq`;
export const INGEST_FUNCTION_NAME = `${PROJECT_NAME}-ingest`;
/** It checks every hour that mail still arrives (#114). */
export const MAIL_PROBER_FUNCTION_NAME = `${PROJECT_NAME}-mail-prober`;
export const MAIL_PROBER_RULE_NAME = `${PROJECT_NAME}-mail-prober`;
export const ACTIVATOR_FUNCTION_NAME = `${PROJECT_NAME}-ruleset-activator`;
export const ALARM_TOPIC_NAME = `${PROJECT_NAME}-alarms`;
/** mailctl finds the pool by this name, so exactly one pool may carry it. */
export const USER_POOL_NAME = `${PROJECT_NAME}-users`;
export const USER_POOL_CLIENT_NAME = `${PROJECT_NAME}-web`;
export const SIGNIN_GUARD_FUNCTION_NAME = `${PROJECT_NAME}-signin-guard`;
export const API_FUNCTION_NAME = `${PROJECT_NAME}-api`;
export const ADMIN_USERS_FUNCTION_NAME = `${PROJECT_NAME}-admin-users`;
export const ADMIN_DOMAINS_FUNCTION_NAME = `${PROJECT_NAME}-admin-domains`;
export const DOMAIN_CHECKER_FUNCTION_NAME = `${PROJECT_NAME}-domain-checker`;
export const DOMAIN_CHECKER_RULE_NAME = `${PROJECT_NAME}-domain-checker`;
export const TRASH_PURGER_FUNCTION_NAME = `${PROJECT_NAME}-trash-purger`;
export const TRASH_PURGER_RULE_NAME = `${PROJECT_NAME}-trash-purger`;
export const JANITOR_FUNCTION_NAME = `${PROJECT_NAME}-janitor`;
export const JANITOR_RULE_NAME = `${PROJECT_NAME}-janitor`;
/** Password recovery (#114): the only API function with routes for people who are not signed in. */
export const RECOVERY_FUNCTION_NAME = `${PROJECT_NAME}-recovery`;
export const SUBMIT_FUNCTION_NAME = `${PROJECT_NAME}-submit`;
export const MAILBOX_FUNCTION_NAME = `${PROJECT_NAME}-mailbox`;
export const SENDER_FUNCTION_NAME = `${PROJECT_NAME}-sender`;
export const OUTBOUND_QUEUE_NAME = `${PROJECT_NAME}-outbound`;
export const OUTBOUND_DLQ_NAME = `${PROJECT_NAME}-outbound-dlq`;
/** SES delivery events of the configuration set (#20): rule, queue and function. */
export const SES_EVENTS_RULE_NAME = `${PROJECT_NAME}-ses-events`;
export const SES_EVENTS_QUEUE_NAME = `${PROJECT_NAME}-ses-events`;
export const SES_EVENTS_DLQ_NAME = `${PROJECT_NAME}-ses-events-dlq`;
export const EVENTS_FUNCTION_NAME = `${PROJECT_NAME}-events`;
/** Notifications of new mail (#28): the deliveries' events, and the function that sends them. */
export const NOTICES_QUEUE_NAME = `${PROJECT_NAME}-notices`;
export const NOTICES_DLQ_NAME = `${PROJECT_NAME}-notices-dlq`;
export const NOTIFIER_FUNCTION_NAME = `${PROJECT_NAME}-notifier`;
export const PUSH_KEY_FUNCTION_NAME = `${PROJECT_NAME}-push-key`;
/** The private key of Web Push, a SecureString. Browsers are bound to it: losing it turns every device off. */
export const PUSH_KEY_PARAMETER = `/mail/${PROJECT_NAME}/vapid-private-key`;
/** The hosted domains' own names on the web (MailHosts, #114). */
export const DOMAIN_HOSTS_FUNCTION_NAME = `${PROJECT_NAME}-domain-hosts`;
export const DOMAIN_HOSTS_RULE_NAME = `${PROJECT_NAME}-domain-hosts`;
export const HOSTS_EDGE_FUNCTION_NAME = `${PROJECT_NAME}-hosts`;
export const CONNECTION_GROUP_NAME = `${PROJECT_NAME}-hosts`;
/** The one CloudWatch dashboard of the platform (#25). */
export const DASHBOARD_NAME = PROJECT_NAME;
/**
 * The webmail HTTP API's ID, kept for the dashboard: a parameter, not a
 * stack export, so the API can still be replaced (#25). SSM reserves names
 * that begin with "aws", so this one begins with /mail.
 */
export const HTTP_API_ID_PARAMETER = `/mail/${PROJECT_NAME}/http-api-id`;
/** Every message the platform sends through SES uses it (#19; events in #20). */
export const SES_CONFIGURATION_SET_NAME = PROJECT_NAME;
/**
 * The tag on every SES identity the project creates (backend/internal/sesidentity).
 * The account's SES is shared (ADR-012): the admin-domains role touches only these.
 */
export const SES_IDENTITY_TAG = { key: 'managed-by', value: PROJECT_NAME } as const;
/** The tag on every CloudFront distribution tenant the project creates; its function may change no others. */
export const HOSTS_TENANT_TAG = { key: 'managed-by', value: PROJECT_NAME } as const;
export const HTTP_API_NAME = `${PROJECT_NAME}-api`;
export const SPA_FUNCTION_NAME = `${PROJECT_NAME}-web-spa`;
export const SECURITY_HEADERS_POLICY_NAME = `${PROJECT_NAME}-web-security`;
export const API_HEADERS_POLICY_NAME = `${PROJECT_NAME}-api-security`;
export const WEB_DEPLOY_FUNCTION_NAME = `${PROJECT_NAME}-web-deploy`;

/** Where the receipt rule writes raw messages; ingest only reads keys under it. */
export const RAW_MAIL_PREFIX = 'inbound/';
/** Queued outbound messages; kept, since the Sent and local copies point at them. */
export const OUTBOUND_PREFIX = 'outbound/';
/** Each queued message's envelope (Bcc included), apart so readers of outbound/* never see it. */
export const ENVELOPE_PREFIX = 'envelopes/';
/**
 * Starts the IDs of jobs nobody keeps a copy of: forwarded copies and
 * confirmation codes (backend/internal/outbound/submit.go, ShortLivedPrefix).
 * The bucket deletes everything stored under them after a month.
 */
export const SHORT_LIVED_ID_PREFIX = 'TMP';
/** Delivery reports (DSNs) the platform writes for the sender's Inbox (#20). */
export const DSN_PREFIX = 'dsn/';
/** A message's parsed form, which the readers of every copy use. */
export const PARSED_PREFIX = 'parsed/';
/** Drafts the mailbox function keeps in the Drafts folder (#18); their parsed form is parsed/draft-*. */
export const DRAFTS_PREFIX = 'drafts/';
export const PARSED_DRAFTS_PREFIX = 'parsed/draft-';
/** Files users upload to send (#18), under their user ID; tmp/ expires after a day. */
export const UPLOADS_PREFIX = 'tmp/uploads/';
/** Attachments the webmail function took out of messages for download (#85); tmp/ expires after a day. */
export const ATTACHMENT_COPIES_PREFIX = 'tmp/attachments/';
/** Tag on raw mail that no mailbox received; the bucket lifecycle expires it. */
export const UNROUTED_TAG = { key: 'unrouted', value: 'true' } as const;

/** S3 names are global, so the bucket name carries the account and region. */
export function mailStoreBucketName(account: string, region: string): string {
  return `${PROJECT_NAME}-store-${account}-${region}`;
}

/** The account's CloudTrail trail (MailAudit, #114). */
export const AUDIT_TRAIL_NAME = `${PROJECT_NAME}-trail`;

/** The trail's log files; S3 names are global like the mail store's. */
export function auditBucketName(account: string, region: string): string {
  return `${PROJECT_NAME}-audit-${account}-${region}`;
}

/** The webmail's static files; S3 names are global like the mail store's. */
export function webBucketName(account: string, region: string): string {
  return `${PROJECT_NAME}-web-${account}-${region}`;
}

/**
 * Daily recipients one user, and one domain, may send to (#19). The domain's
 * limit stays well above the user's, so one mailbox cannot use it all.
 * Automatic replies have their own, lower limit (#23).
 */
export const SEND_LIMITS = { perUser: 200, perDomain: 1000 };

/** CDK bootstrap guard (#35): the CloudFormation execution role's only policy, and the boundary on it and on every role it creates. */
export const CDK_EXECUTION_POLICY_NAME = `${PROJECT_NAME}-cdk-execution`;
export const CDK_BOUNDARY_POLICY_NAME = `${PROJECT_NAME}-cdk-boundary`;
