import { type App, Tags } from 'aws-cdk-lib';
import { AccessStack } from './access-stack';
import { ApiStack } from './api-stack';
import { AuthStack } from './auth-stack';
import { type AppConfig, PROJECT_NAME, REGION } from './config';
import { DataStack } from './data-stack';
import { FoundationStack } from './foundation-stack';
import { GithubOidcStack } from './github-oidc-stack';
import { InboundStack } from './inbound-stack';
import { OutboundStack } from './outbound-stack';
import { WEB_DIST_DIR, WebStack } from './web-stack';
import { ObservabilityStack } from './observability-stack';

export const STACK_IDS = {
  githubOidc: 'MailGithubOidc',
  foundation: 'MailFoundation',
  access: 'MailAccess',
  data: 'MailData',
  inbound: 'MailInbound',
  outbound: 'MailOutbound',
  auth: 'MailAuth',
  api: 'MailApi',
  web: 'MailWeb',
  observability: 'MailObservability',
} as const;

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

  const outbound = new OutboundStack(app, STACK_IDS.outbound, {
    env,
    description: 'Outbound mail: SQS, the sender Lambda and the SES configuration set for aws-serverless-mail',
    table: data.table,
    bucket: data.bucket,
    alarmTopic: foundation.alarmTopic,
  });

  new InboundStack(app, STACK_IDS.inbound, {
    env,
    description: 'Inbound mail: SES receipt rule, SNS, SQS and the ingest Lambda for aws-serverless-mail',
    table: data.table,
    bucket: data.bucket,
    alarmTopic: foundation.alarmTopic,
    outboundQueue: outbound.queue,
  });

  const auth = new AuthStack(app, STACK_IDS.auth, {
    env,
    description: 'Cognito user pool and sign-in guard for aws-serverless-mail',
    table: data.table,
    alarmTopic: foundation.alarmTopic,
    mailFrom: config.authMailFrom,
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
    noticeFrom: config.authMailFrom,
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
    siteDir: options.siteDir ?? WEB_DIST_DIR,
    web: config.web,
  });

  if (config.identityCenter) {
    new AccessStack(app, STACK_IDS.access, {
      env,
      description: 'IAM Identity Center group and permission sets for aws-serverless-mail',
      ...config.identityCenter,
    });
  }

  Tags.of(app).add('Project', PROJECT_NAME);
}
