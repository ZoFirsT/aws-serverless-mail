import { type App, Stack, Tags } from 'aws-cdk-lib';
import { ManagedPolicy, PermissionsBoundary } from 'aws-cdk-lib/aws-iam';
import { AccessStack } from './access-stack';
import { ApiStack } from './api-stack';
import { AuditStack } from './audit-stack';
import { AuthStack } from './auth-stack';
import { CdkGuardStack } from './cdk-guard-stack';
import { type AppConfig, PROJECT_NAME, REGION } from './config';
import { DataStack } from './data-stack';
import { DomainHostsStack } from './domain-hosts-stack';
import { CDK_BOUNDARY_POLICY_NAME } from './names';
import { FoundationStack } from './foundation-stack';
import { GithubOidcStack } from './github-oidc-stack';
import { InboundStack } from './inbound-stack';
import { OutboundStack } from './outbound-stack';
import { NotificationsStack } from './notifications-stack';
import { WEB_DIST_DIR, WebStack } from './web-stack';
import { ObservabilityStack } from './observability-stack';

export const STACK_IDS = {
  githubOidc: 'MailGithubOidc',
  foundation: 'MailFoundation',
  access: 'MailAccess',
  data: 'MailData',
  notifications: 'MailNotifications',
  inbound: 'MailInbound',
  outbound: 'MailOutbound',
  auth: 'MailAuth',
  hosts: 'MailHosts',
  api: 'MailApi',
  web: 'MailWeb',
  observability: 'MailObservability',
  cdkGuard: 'MailCdkGuard',
  audit: 'MailAudit',
} as const;

/** Whom push services contact about this sender, if the webmail has no name of its own. */
const PROJECT_URL = 'https://github.com/ZoFirsT/aws-serverless-mail';

export interface BuildOptions {
  /** The built webmail; defaults to web/dist. */
  readonly siteDir?: string;
}

/** Adds every stack to `app`. `account` comes from CDK_DEFAULT_ACCOUNT at deploy time. */
export function buildApp(app: App, config: AppConfig, account: string | undefined, options: BuildOptions = {}): void {
  const env = { account, region: REGION };

  new GithubOidcStack(app, STACK_IDS.githubOidc, {
    env,
    description: 'GitHub Actions OIDC roles for aws-serverless-mail',
    subjectPrefix: config.githubSubjectPrefix,
    existingProviderArn: config.existingGithubOidcProviderArn,
  });

  const foundation = new FoundationStack(app, STACK_IDS.foundation, {
    env,
    description: 'Account guardrails (budgets) for aws-serverless-mail',
    alertEmail: config.alertEmail,
    monthlyBudgetUsd: config.monthlyBudgetUsd,
  });

  const data = new DataStack(app, STACK_IDS.data, {
    env,
    description: 'Mailbox table and S3 mail store for aws-serverless-mail',
    terminationProtection: true,
    uploadOrigins: config.web ? [`https://${config.web.domain}`] : [],
  });

  const notifications = new NotificationsStack(app, STACK_IDS.notifications, {
    env,
    description: 'New-mail notifications: SQS, the notifier Lambda and the Web Push key for aws-serverless-mail',
    table: data.table,
    alarmTopic: foundation.alarmTopic,
    contact: config.web ? `https://${config.web.domain}` : PROJECT_URL,
  });

  const outbound = new OutboundStack(app, STACK_IDS.outbound, {
    env,
    description: 'Outbound mail: SQS, the sender Lambda and the SES configuration set for aws-serverless-mail',
    table: data.table,
    bucket: data.bucket,
    alarmTopic: foundation.alarmTopic,
    noticesQueue: notifications.queue,
  });

  new InboundStack(app, STACK_IDS.inbound, {
    env,
    description: 'Inbound mail: SES receipt rule, SNS, SQS and the ingest Lambda for aws-serverless-mail',
    table: data.table,
    bucket: data.bucket,
    alarmTopic: foundation.alarmTopic,
    outboundQueue: outbound.queue,
    noticesQueue: notifications.queue,
    probeFrom: config.authMailFrom,
  });

  const auth = new AuthStack(app, STACK_IDS.auth, {
    env,
    description: 'Cognito user pool and sign-in guard for aws-serverless-mail',
    table: data.table,
    alarmTopic: foundation.alarmTopic,
    mailFrom: config.authMailFrom,
  });

  // mail.<domain> leads to the webmail's own name, so it needs one.
  const hosts =
    config.web &&
    new DomainHostsStack(app, STACK_IDS.hosts, {
      env,
      description: "The hosted domains' own names, mail.<domain> and mta-sts.<domain>, for aws-serverless-mail",
      table: data.table,
      alarmTopic: foundation.alarmTopic,
      web: config.web,
    });

  const api = new ApiStack(app, STACK_IDS.api, {
    env,
    description: 'Webmail REST API (HTTP API + Lambda) for aws-serverless-mail',
    table: data.table,
    bucket: data.bucket,
    userPool: auth.userPool,
    userPoolClient: auth.userPoolClient,
    alarmTopic: foundation.alarmTopic,
    outboundQueue: outbound.queue,
    pushPublicKey: notifications.publicKey,
    noticeFrom: config.authMailFrom,
    domainHosts: hosts && config.web && { endpoint: hosts.endpoint, webHost: config.web.domain },
  });

  const observability = new ObservabilityStack(app, STACK_IDS.observability, {
    env,
    description: 'Dashboard and account-wide alarms for aws-serverless-mail',
    alarmTopic: foundation.alarmTopic,
  });
  // It reads the API ID MailApi writes to Parameter Store.
  observability.addDependency(api);

  new WebStack(app, STACK_IDS.web, {
    env,
    description: 'Webmail hosting (CloudFront, S3) for aws-serverless-mail',
    httpApi: api.httpApi,
    userPool: auth.userPool,
    userPoolClient: auth.userPoolClient,
    passwordRecovery: config.authMailFrom !== undefined,
    siteDir: options.siteDir ?? WEB_DIST_DIR,
    web: config.web,
  });

  // Every stack deployed through the CDK roles: each role it creates carries
  // the boundary the execution role itself is held to (#35).
  for (const stack of app.node.children.filter((c): c is Stack => c instanceof Stack)) {
    PermissionsBoundary.of(stack).apply(ManagedPolicy.fromManagedPolicyName(stack, 'CdkBoundary', CDK_BOUNDARY_POLICY_NAME));
  }

  // Deployed only with direct admin credentials, never by CI.
  if (config.cdkGuard) {
    new CdkGuardStack(app, STACK_IDS.cdkGuard, {
      env,
      description: 'Execution policy and permissions boundary for the CDK bootstrap roles of aws-serverless-mail',
    });
  }

  // Deployed only with direct admin credentials, never by CI, so the roles
  // that deploy the app cannot change the record of what they did.
  if (config.audit) {
    new AuditStack(app, STACK_IDS.audit, {
      env,
      description: 'CloudTrail trail of the account management events, for aws-serverless-mail',
    });
  }

  if (config.identityCenter) {
    new AccessStack(app, STACK_IDS.access, {
      env,
      description: 'IAM Identity Center group and permission sets for aws-serverless-mail',
      ...config.identityCenter,
    });
  }

  Tags.of(app).add('Project', PROJECT_NAME);
}
