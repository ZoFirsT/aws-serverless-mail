import { CfnOutput, Duration, Stack, type StackProps } from 'aws-cdk-lib';
import { AccessLogFormat } from 'aws-cdk-lib/aws-apigateway';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpUserPoolAuthorizer } from 'aws-cdk-lib/aws-apigatewayv2-authorizers';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as cognito from 'aws-cdk-lib/aws-cognito';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import type * as s3 from 'aws-cdk-lib/aws-s3';
import type * as sns from 'aws-cdk-lib/aws-sns';
import * as ssm from 'aws-cdk-lib/aws-ssm';
import type * as sqs from 'aws-cdk-lib/aws-sqs';
import type { Construct } from 'constructs';
import { alarmOnErrors } from './alarms';
import { createDomainChecker } from './domain-checker';
import { goFunction } from './go-code';
import { createJanitor } from './janitor';
import {
  ADMIN_DOMAINS_FUNCTION_NAME,
  ATTACHMENT_COPIES_PREFIX,
  ADMIN_USERS_FUNCTION_NAME,
  API_FUNCTION_NAME,
  DRAFTS_PREFIX,
  DSN_PREFIX,
  ENVELOPE_PREFIX,
  SEND_LIMITS,
  HTTP_API_ID_PARAMETER,
  HTTP_API_NAME,
  MAILBOX_FUNCTION_NAME,
  OUTBOUND_PREFIX,
  PARSED_DRAFTS_PREFIX,
  RAW_MAIL_PREFIX,
  SES_IDENTITY_TAG,
  SUBMIT_FUNCTION_NAME,
  UPLOADS_PREFIX,
} from './names';
import { createRecovery } from './recovery';
import { grantScopedWrites, type ScopedWrite, TABLE_READS } from './table-grants';
import { createTrashPurger } from './trash-purger';

const API_TIMEOUT = Duration.seconds(10);
const API_MEMORY_MB = 256;
/** The webmail function takes attachments of up to 40 MB out of messages (#85). */
const WEBMAIL_MEMORY_MB = 512;
/** Time to take a large attachment out on a cold start, inside the HTTP API's 30 s. */
const WEBMAIL_TIMEOUT = Duration.seconds(20);
/** The send function builds messages with up to 25 MB of files (34 MB in base64). */
const SUBMIT_MEMORY_MB = 1024;
/** The mailbox function reads and writes a draft of up to 25 MB of files whole (#86), as the send function does. */
const MAILBOX_MEMORY_MB = SUBMIT_MEMORY_MB;
/** Inside the HTTP API's 30 s, with time to read and write 25 MB of files. */
const SUBMIT_TIMEOUT = Duration.seconds(25);
const MAILBOX_TIMEOUT = SUBMIT_TIMEOUT;
/** The account's Lambda concurrency quota is 10 until raised (#3). */
const THROTTLE = { rateLimit: 10, burstLimit: 20 };
const ACCESS_LOG_RETENTION = logs.RetentionDays.THREE_MONTHS;
/**
 * One JSON line per request, rejected ones included. IDs and status only:
 * no emails (ADR-013), no headers, paths or query strings.
 */
const ACCESS_LOG_FORMAT = {
  requestId: '$context.requestId',
  time: '$context.requestTimeEpoch',
  ip: '$context.identity.sourceIp',
  route: '$context.routeKey',
  status: '$context.status',
  sub: '$context.authorizer.claims.sub',
  authError: '$context.authorizer.error',
  integrationError: '$context.integrationErrorMessage',
  ms: '$context.responseLatency',
};
const ALARM_PERIOD = Duration.minutes(5);
/** A few 503s from a throttled table are normal; a burst is not. */
const SERVER_ERROR_THRESHOLD = 5;

export interface ApiStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly bucket: s3.IBucket;
  readonly userPool: cognito.IUserPool;
  readonly userPoolClient: cognito.IUserPoolClient;
  readonly alarmTopic: sns.ITopic;
  /** The send function queues message IDs here (#19). */
  readonly outboundQueue: sqs.IQueue;
  /** The key browsers subscribe to notifications with (#28). */
  readonly pushPublicKey: string;
  /**
   * The platform address (Cognito's invitation sender) the domain checker
   * tells admins from (#16), and password recovery sends codes from (#114).
   * Unset, nobody is told, and there is no password recovery.
   */
  readonly noticeFrom?: string;
  /** What the admin pages say about the domains' own names (MailHosts). Unset, they say nothing. */
  readonly domainHosts?: DomainHostsProps;
}

export interface DomainHostsProps {
  /** The CloudFront name that the domains' names point to. */
  readonly endpoint: string;
  readonly webHost: string;
}

/** The settings of the functions that show a domain (api.Server.Hosts). */
function domainHostsEnvironment(hosts: DomainHostsProps | undefined): Record<string, string> {
  return hosts ? { HOSTS_ENDPOINT: hosts.endpoint, WEB_HOST: hosts.webHost } : {};
}

/**
 * The webmail function reads and renders mail. It writes only aliases and the
 * append-only audit log (#15), and only checks DOM# (the domain is hosted) and
 * SUB# (the acting admin still may act). Mailbox state, principals and mail
 * stay read-only to it.
 */
const WEBMAIL_WRITES: readonly ScopedWrite[] = [
  { keys: ['ADDR#*', 'ALS#*'], actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'] },
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
  { keys: ['DOM#*', 'SUB#*'], actions: ['dynamodb:ConditionCheckItem'] },
];

/**
 * The user-management function creates and deletes mailboxes and changes
 * principals. It is separate so that the function exposed to mail content never
 * holds these grants. USR#{id} also holds the user's mail, and IAM cannot narrow
 * by sort key, so this role could overwrite or delete mail; its code only writes
 * and deletes #STATE, and creates folders. UpdateItem on SUB# could create an
 * item; the store's conditions never do.
 */
const USER_ADMIN_WRITES: readonly ScopedWrite[] = [
  // A new mailbox claims its address, a suspension marks it, and a deletion frees it (#183).
  { keys: ['ADDR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
  { keys: ['DOM#*'], actions: ['dynamodb:ConditionCheckItem'] },
  // The mailbox entry, #STATE (quota, sign-in) and the system folders.
  { keys: ['MBX#*', 'USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  // Role, status, and the link of a sign-in that is new or deleted; the acting admin's check.
  { keys: ['SUB#*'], actions: ['dynamodb:UpdateItem', 'dynamodb:DeleteItem', 'dynamodb:ConditionCheckItem'] },
  // The list of deleted mailboxes, whose mail the trash purger erases.
  { keys: ['DELETED'], actions: ['dynamodb:PutItem'] },
  // A reset forgets the user's recovery address (#114) and the devices that show new mail (#28).
  { keys: ['RCV#*'], actions: ['dynamodb:DeleteItem'] },
  { keys: ['PUSH#*'], actions: ['dynamodb:UpdateItem'] },
];

/**
 * The domain-management function adds domains, changes their status and
 * catch-all, and deletes empty ones. DOM#{domain} holds only the domain's
 * metadata (#META), and DOMAINS is the registry of hosted domains.
 */
const DOMAIN_ADMIN_WRITES: readonly ScopedWrite[] = [
  { keys: ['DOM#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  { keys: ['DOMAINS'], actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'] },
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
  // ADDR#: the new catch-all is an existing address. DOM#: an alias domain's target is a hosted
  // primary domain. SUB#: the acting admin's role, checked again.
  { keys: ['ADDR#*', 'DOM#*', 'SUB#*'], actions: ['dynamodb:ConditionCheckItem'] },
];

/**
 * The mailbox function changes messages (#21): flags, moves and expunges,
 * and keeps drafts (#18). USR#{id} holds the user's messages, folders,
 * #STATE and tombstones; IAM cannot narrow by sort key, so this role could
 * also change #STATE (the quota), which its code never does. BLOB#: the
 * reference count of a raw message a user expunges, or of a draft. In S3 it
 * touches only the objects of drafts (createMailboxFunction).
 */
const MAILBOX_WRITES: readonly ScopedWrite[] = [
  { keys: ['USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  { keys: ['BLOB#*'], actions: ['dynamodb:UpdateItem'] },
  // The daily count of forwarding confirmation codes (#23).
  { keys: ['FWS#*'], actions: ['dynamodb:UpdateItem'] },
  // The devices that show the user's new mail (#28).
  { keys: ['PUSH#*'], actions: ['dynamodb:UpdateItem'] },
];

/** The send function counts recipients against the daily limits, and keeps idempotency keys. */
const SEND_WRITES: readonly ScopedWrite[] = [
  { keys: ['SNDC#*'], actions: ['dynamodb:UpdateItem'] },
  // Idempotency keys of sends (#18): claimed, then marked done or released.
  { keys: ['SNDK#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'] },
];

const COGNITO_USER_ACTIONS = [
  'cognito-idp:AdminCreateUser',
  // Resets by an admin: the authenticator app, and a temporary password.
  'cognito-idp:AdminDeleteSoftwareToken',
  // A deleted mailbox takes its sign-in with it (#183).
  'cognito-idp:AdminDeleteUser',
  'cognito-idp:AdminGetUser',
  'cognito-idp:AdminSetUserPassword',
  'cognito-idp:AdminUserGlobalSignOut',
];

interface Route {
  readonly path: string;
  readonly method: apigw.HttpMethod;
}

/** The routes the user-management function serves; everything else is webmail. */
const USER_ROUTES: readonly Route[] = [
  { path: '/api/admin/domains/{domain}/users', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}/users/{local}/invite', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}/users/{local}/password-reset', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}/users/{local}/totp-reset', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}/users/{local}', method: apigw.HttpMethod.PATCH },
  { path: '/api/admin/domains/{domain}/users/{local}', method: apigw.HttpMethod.DELETE },
];

/**
 * The routes the mailbox function serves: message changes, the user's
 * signature and sender name, settings kept with the user's own items (USR#{id}), and
 * the user's drafts (#18), saved to and discarded from the Drafts folder.
 */
const MAILBOX_ROUTES: readonly Route[] = [
  { path: '/api/messages/{folder}/{uid}', method: apigw.HttpMethod.PATCH },
  { path: '/api/messages/{folder}/{uid}/move', method: apigw.HttpMethod.POST },
  { path: '/api/messages/{folder}/{uid}', method: apigw.HttpMethod.DELETE },
  // Up to 50 messages at once (#75).
  { path: '/api/messages/{folder}/bulk', method: apigw.HttpMethod.POST },
  { path: '/api/settings/signature', method: apigw.HttpMethod.PUT },
  { path: '/api/settings/sender-name', method: apigw.HttpMethod.PUT },
  { path: '/api/settings/vacation', method: apigw.HttpMethod.PUT },
  // Forwarding to a verified outside address (#23).
  { path: '/api/settings/forwarding', method: apigw.HttpMethod.PUT },
  { path: '/api/settings/forwarding/verify', method: apigw.HttpMethod.POST },
  { path: '/api/settings/forwarding', method: apigw.HttpMethod.DELETE },
  // Notifications of new mail (#28); reading them too, as this function knows the key.
  { path: '/api/settings/notifications', method: apigw.HttpMethod.GET },
  { path: '/api/settings/notifications', method: apigw.HttpMethod.PUT },
  { path: '/api/settings/notifications/devices', method: apigw.HttpMethod.POST },
  { path: '/api/settings/notifications/devices/{device}', method: apigw.HttpMethod.DELETE },
  { path: '/api/drafts', method: apigw.HttpMethod.POST },
  { path: '/api/drafts/{uid}', method: apigw.HttpMethod.DELETE },
];

/** The route the send function serves. */
const SEND_ROUTES: readonly Route[] = [
  { path: '/api/send', method: apigw.HttpMethod.POST },
  // Signs the upload of a file to send (#18).
  { path: '/api/uploads', method: apigw.HttpMethod.POST },
];

/** The routes the domain-management function serves. */
const DOMAIN_ROUTES: readonly Route[] = [
  { path: '/api/admin/domains', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}/identity', method: apigw.HttpMethod.POST },
  // Looks the domain's DNS records up at once (#16).
  { path: '/api/admin/domains/{domain}/check', method: apigw.HttpMethod.POST },
  { path: '/api/admin/domains/{domain}', method: apigw.HttpMethod.PATCH },
  { path: '/api/admin/domains/{domain}', method: apigw.HttpMethod.DELETE },
];

/**
 * The webmail API (architecture section 9): an HTTP API whose routes need a
 * Cognito access token for the web client, all but the two for a forgotten
 * password (recovery.ts), in front of one Go Lambda per area.
 * The webmail function serves mail and the admin reads and alias writes; the
 * user-management and domain-management functions (#15) serve only their
 * write routes, each with the grants those need (WEBMAIL_WRITES,
 * USER_ADMIN_WRITES, DOMAIN_ADMIN_WRITES).
 */
export class ApiStack extends Stack {
  readonly httpApi: apigw.HttpApi;

  constructor(scope: Construct, id: string, props: ApiStackProps) {
    super(scope, id, props);
    const webmail = this.createWebmailFunction(props);
    const users = this.createUserAdminFunction(props);
    const domains = this.createDomainAdminFunction(props);
    const send = this.createSendFunction(props);
    const mailbox = this.createMailboxFunction(props);
    createDomainChecker(this, props);
    createTrashPurger(this, props);
    createJanitor(this, props);
    this.httpApi = this.createHttpApi(webmail, props.userPool, props.userPoolClient);
    const stage = this.createStage(this.httpApi);
    addRoutes(this.httpApi, 'UsersIntegration', users, USER_ROUTES);
    addRoutes(this.httpApi, 'DomainsIntegration', domains, DOMAIN_ROUTES);
    addRoutes(this.httpApi, 'SendIntegration', send, SEND_ROUTES);
    addRoutes(this.httpApi, 'MailboxIntegration', mailbox, MAILBOX_ROUTES);
    if (props.noticeFrom) {
      createRecovery(this, { ...props, noticeFrom: props.noticeFrom, httpApi: this.httpApi, stage });
    }
    this.createAlarm(this.httpApi, props.alarmTopic);
    const crashes: readonly [lambda.IFunction, string, string][] = [
      [webmail, API_FUNCTION_NAME, 'webmail reads fail'],
      [users, ADMIN_USERS_FUNCTION_NAME, 'mailbox administration fails'],
      [domains, ADMIN_DOMAINS_FUNCTION_NAME, 'domain administration fails'],
      [send, SUBMIT_FUNCTION_NAME, 'users cannot send'],
      [mailbox, MAILBOX_FUNCTION_NAME, 'message changes and drafts fail'],
    ];
    for (const [fn, name, what] of crashes) {
      alarmOnErrors(this, fn, name, props.alarmTopic, what);
    }
    new CfnOutput(this, 'ApiUrl', { value: this.httpApi.apiEndpoint });
    new ssm.StringParameter(this, 'HttpApiIdParameter', {
      parameterName: HTTP_API_ID_PARAMETER,
      description: 'The webmail HTTP API ID, for the dashboard (MailObservability)',
      stringValue: this.httpApi.apiId,
    });
  }

  private createWebmailFunction({ table, bucket, userPool, userPoolClient, domainHosts }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'ApiFunction', API_FUNCTION_NAME, 'api', {
      description: 'Webmail REST API',
      memorySize: WEBMAIL_MEMORY_MB,
      timeout: WEBMAIL_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        BUCKET_NAME: bucket.bucketName,
        // The function checks a token's issuer and client again (defense in depth).
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
        ...domainHostsEnvironment(domainHosts),
      },
    });
    // BatchGetItem: the admin lists join directory entries with #STATE and SUB# (#15).
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
    // GET /api/changes reads the delta-sync index (#75); the code keeps each user to their own partition.
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${table.tableArn}/index/GSI2`] }));
    grantScopedWrites(fn, table, WEBMAIL_WRITES);
    // Parsed bodies are read; raw messages are signed for download with these credentials.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject'],
        resources: [
          bucket.arnForObjects('parsed/*'),
          bucket.arnForObjects(`${RAW_MAIL_PREFIX}*`),
          // Sent copies, and local copies of outbound mail, point at the outbox.
          bucket.arnForObjects(`${OUTBOUND_PREFIX}*`),
          // Delivery reports the platform puts in the Inbox (#20).
          bucket.arnForObjects(`${DSN_PREFIX}*`),
          // Drafts in the Drafts folder (#18).
          bucket.arnForObjects(`${DRAFTS_PREFIX}*`),
        ],
      }),
    );
    // Attachments taken out of a message once, then downloaded from the copy (#85).
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject', 's3:PutObject'],
        resources: [bucket.arnForObjects(`${ATTACHMENT_COPIES_PREFIX}*`)],
      }),
    );
    return fn;
  }

  private createUserAdminFunction({ table, userPool, userPoolClient }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'AdminUsersFunction', ADMIN_USERS_FUNCTION_NAME, 'admin-users', {
      description: 'Admin API: create mailboxes, change roles, status and quotas',
      memorySize: API_MEMORY_MB,
      timeout: API_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
      },
    });
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
    grantScopedWrites(fn, table, USER_ADMIN_WRITES);
    // Admins create, reset and delete mailbox sign-ins, and end a suspended user's sessions.
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: COGNITO_USER_ACTIONS, resources: [userPool.userPoolArn] }));
    return fn;
  }

  private createDomainAdminFunction({ table, userPool, userPoolClient, noticeFrom, domainHosts }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'AdminDomainsFunction', ADMIN_DOMAINS_FUNCTION_NAME, 'admin-domains', {
      description: 'Admin API: add and delete domains with their SES identities, change status and catch-all',
      memorySize: API_MEMORY_MB,
      timeout: API_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
        ...domainHostsEnvironment(domainHosts),
      },
    });
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
    grantScopedWrites(fn, table, DOMAIN_ADMIN_WRITES);
    const identities = this.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' });
    // A new identity must carry the project's tag, and only that tag. Tagging on
    // create needs ses:TagResource, which IAM cannot tell from tagging an existing
    // identity (no resource tag exists yet), so this role could tag another
    // workload's identity, and then change or delete it. The code never calls
    // TagResource, and deletes only what it reads the tag on.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['ses:CreateEmailIdentity', 'ses:TagResource'],
        resources: [identities],
        conditions: {
          StringEquals: { [`aws:RequestTag/${SES_IDENTITY_TAG.key}`]: SES_IDENTITY_TAG.value },
          'ForAllValues:StringEquals': { 'aws:TagKeys': [SES_IDENTITY_TAG.key] },
        },
      }),
    );
    // Only the project's identities are read, changed or deleted, never another workload's.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: [
          'ses:GetEmailIdentity',
          'ses:PutEmailIdentityMailFromAttributes',
          'ses:PutEmailIdentityFeedbackAttributes',
          'ses:DeleteEmailIdentity',
        ],
        resources: [identities],
        conditions: { StringEquals: { [`aws:ResourceTag/${SES_IDENTITY_TAG.key}`]: SES_IDENTITY_TAG.value } },
      }),
    );
    // Invitations and password codes go out from the platform's own identity:
    // whatever its tags, this role may not tag or delete it.
    if (noticeFrom) {
      const platformIdentity = noticeFrom.slice(noticeFrom.indexOf('@') + 1);
      fn.addToRolePolicy(
        new iam.PolicyStatement({
          effect: iam.Effect.DENY,
          actions: ['ses:TagResource', 'ses:DeleteEmailIdentity'],
          resources: [this.formatArn({ service: 'ses', resource: 'identity', resourceName: platformIdentity })],
        }),
      );
    }
    return fn;
  }

  private createMailboxFunction({ table, bucket, userPool, userPoolClient, outboundQueue, pushPublicKey }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'MailboxFunction', MAILBOX_FUNCTION_NAME, 'mailbox', {
      description: 'Mailbox API: mark, move and delete messages; sender name, signature, drafts, automatic reply, forwarding and notifications',
      memorySize: MAILBOX_MEMORY_MB,
      timeout: MAILBOX_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
        BUCKET_NAME: bucket.bucketName,
        OUTBOUND_QUEUE_URL: outboundQueue.queueUrl,
        PUSH_PUBLIC_KEY: pushPublicKey,
      },
    });
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
    grantScopedWrites(fn, table, MAILBOX_WRITES);
    // A draft's files (#86): the user's uploads, the received or sent mail it
    // takes attachments from, and its own previous draft.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject'],
        resources: [UPLOADS_PREFIX, RAW_MAIL_PREFIX, OUTBOUND_PREFIX, DRAFTS_PREFIX].map((p) => bucket.arnForObjects(`${p}*`)),
      }),
    );
    // Forwarding confirmation codes (#23) go out through the outbox; the sender checks every job again.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [bucket.arnForObjects(`${OUTBOUND_PREFIX}*`), bucket.arnForObjects(`${ENVELOPE_PREFIX}*`)],
      }),
    );
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['sqs:SendMessage'], resources: [outboundQueue.queueArn] }));
    // A draft's MIME and parsed form, written at each save and deleted when
    // replaced or discarded; the parsed form of other mail stays out of reach.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject', 's3:DeleteObject'],
        resources: [bucket.arnForObjects(`${DRAFTS_PREFIX}*`), bucket.arnForObjects(`${PARSED_DRAFTS_PREFIX}*`)],
      }),
    );
    return fn;
  }

  private createSendFunction({ table, bucket, userPool, userPoolClient, outboundQueue }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'SubmitFunction', SUBMIT_FUNCTION_NAME, 'submit', {
      description: 'Send API: checks a message and puts it in the outbox',
      memorySize: SUBMIT_MEMORY_MB,
      timeout: SUBMIT_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
        BUCKET_NAME: bucket.bucketName,
        OUTBOUND_QUEUE_URL: outboundQueue.queueUrl,
        SEND_LIMIT_PER_USER: String(SEND_LIMITS.perUser),
        SEND_LIMIT_PER_DOMAIN: String(SEND_LIMITS.perDomain),
      },
    });
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: TABLE_READS, resources: [table.tableArn] }));
    grantScopedWrites(fn, table, SEND_WRITES);
    // This role and ingest's (automatic replies, #23) write the outbox and the envelopes; the sender checks every job again.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:PutObject'],
        resources: [
          bucket.arnForObjects(`${OUTBOUND_PREFIX}*`),
          bucket.arnForObjects(`${ENVELOPE_PREFIX}*`),
          // Signs users' uploads; the signature, not this role, carries the user's prefix.
          bucket.arnForObjects(`${UPLOADS_PREFIX}*`),
        ],
      }),
    );
    // Files to send: uploads, the raw mail a forward takes attachments from
    // (received and sent; reports carry none worth forwarding), and a
    // draft's own files (#86).
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject'],
        resources: [UPLOADS_PREFIX, RAW_MAIL_PREFIX, OUTBOUND_PREFIX, DRAFTS_PREFIX].map((p) => bucket.arnForObjects(`${p}*`)),
      }),
    );
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['sqs:SendMessage'], resources: [outboundQueue.queueArn] }));
    return fn;
  }

  private createHttpApi(
    webmail: lambda.IFunction,
    userPool: cognito.IUserPool,
    userPoolClient: cognito.IUserPoolClient,
  ): apigw.HttpApi {
    const api = new apigw.HttpApi(this, 'HttpApi', {
      apiName: HTTP_API_NAME,
      description: 'Webmail REST API',
      createDefaultStage: false,
      // Checks the issuer (this pool) and the audience (the web client) of every token.
      defaultAuthorizer: new HttpUserPoolAuthorizer('CognitoAuthorizer', userPool, {
        userPoolClients: [userPoolClient],
      }),
    });
    api.addRoutes({
      path: '/api/{proxy+}',
      // These need the JWT authorizer; the function answers unknown routes with 404.
      methods: [
        apigw.HttpMethod.GET,
        apigw.HttpMethod.POST,
        apigw.HttpMethod.PUT,
        apigw.HttpMethod.PATCH,
        apigw.HttpMethod.DELETE,
      ],
      integration: new HttpLambdaIntegration('ApiIntegration', webmail),
    });
    return api;
  }

  private createStage(api: apigw.HttpApi): apigw.HttpStage {
    const accessLogs = new logs.LogGroup(this, 'AccessLogs', {
      logGroupName: `/aws/vendedlogs/${HTTP_API_NAME}-access`,
      retention: ACCESS_LOG_RETENTION,
    });
    return new apigw.HttpStage(this, 'DefaultStage', {
      httpApi: api,
      stageName: '$default',
      autoDeploy: true,
      throttle: THROTTLE,
      accessLogSettings: {
        destination: new apigw.LogGroupLogDestination(accessLogs),
        format: AccessLogFormat.custom(JSON.stringify(ACCESS_LOG_FORMAT)),
      },
    });
  }

  private createAlarm(api: apigw.HttpApi, alarmTopic: sns.ITopic): void {
    const alarm = api
      .metricServerError({ period: ALARM_PERIOD, statistic: 'Sum' })
      .createAlarm(this, 'ServerErrorAlarm', {
        alarmName: `${HTTP_API_NAME}-5xx`,
        alarmDescription: 'The webmail API returned many 5xx responses. Check the aws-serverless-mail-api logs.',
        threshold: SERVER_ERROR_THRESHOLD,
        evaluationPeriods: 1,
        comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
        treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
      });
    alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
  }
}

/** Routes more specific than /api/{proxy+} send these requests to fn, with the default JWT authorizer. */
function addRoutes(api: apigw.HttpApi, id: string, fn: lambda.IFunction, routes: readonly Route[]): void {
  const integration = new HttpLambdaIntegration(id, fn);
  for (const { path, method } of routes) {
    api.addRoutes({ path, methods: [method], integration });
  }
}

/** Grants each write on the table, limited by partition key. ForAllValues passes when the key is absent, so Null requires it. */
