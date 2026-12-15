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
import type { Construct } from 'constructs';
import { goFunction } from './go-code';
import { API_FUNCTION_NAME, HTTP_API_NAME, RAW_MAIL_PREFIX } from './names';

const API_TIMEOUT = Duration.seconds(10);
const API_MEMORY_MB = 256;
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
}

/**
 * What the API may write, by partition key (#15). DOM# (domain status and
 * mailbox entries), SUB#, USR# and mail stay read-only: a write there only
 * appears in a transaction as a condition check.
 */
const ADMIN_WRITES = [
  { keys: ['ADDR#*', 'ALS#*'], actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'] },
  // The audit log is append-only: entries are never replaced or deleted.
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
  { keys: ['DOM#*'], actions: ['dynamodb:ConditionCheckItem'] },
  // Mailboxes: the directory entry, #STATE (quota, sign-in) and system folders.
  { keys: ['MBX#*', 'USR#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'] },
  // Principals: an admin changes a role or status; a link adds the sign-in.
  { keys: ['SUB#*'], actions: ['dynamodb:UpdateItem'] },
];

/**
 * The webmail API (architecture section 9): an HTTP API whose routes all need
 * a Cognito access token for the web client, in front of one Go Lambda.
 * The function reads the table and mail. It writes only the admin items it
 * changes (#15): addresses, alias and mailbox entries, mailbox state,
 * principals and the append-only audit log. It never writes DOM# (domain
 * status, catch-all), mail or blobs. It creates and signs out Cognito users.
 */
export class ApiStack extends Stack {
  readonly httpApi: apigw.HttpApi;

  constructor(scope: Construct, id: string, props: ApiStackProps) {
    super(scope, id, props);
    const fn = this.createFunction(props);
    this.httpApi = this.createHttpApi(fn, props.userPool, props.userPoolClient);
    this.createAlarm(this.httpApi, props.alarmTopic);
    new CfnOutput(this, 'ApiUrl', { value: this.httpApi.apiEndpoint });
  }

  private createFunction({ table, bucket, userPool, userPoolClient }: ApiStackProps): lambda.Function {
    const fn = goFunction(this, 'ApiFunction', API_FUNCTION_NAME, 'api', {
      description: 'Webmail REST API',
      memorySize: API_MEMORY_MB,
      timeout: API_TIMEOUT,
      environment: {
        TABLE_NAME: table.tableName,
        BUCKET_NAME: bucket.bucketName,
        // The function checks a token's issuer and client again (defense in depth).
        USER_POOL_ID: userPool.userPoolId,
        CLIENT_ID: userPoolClient.userPoolClientId,
      },
    });
    // BatchGetItem: the admin lists join directory entries with #STATE and SUB# (#15).
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['dynamodb:GetItem', 'dynamodb:BatchGetItem', 'dynamodb:Query'],
        resources: [table.tableArn],
      }),
    );
    // Admin writes, each limited by partition key. ForAllValues passes when the key
    // is absent, so Null requires it.
    for (const { keys, actions } of ADMIN_WRITES) {
      fn.addToRolePolicy(
        new iam.PolicyStatement({
          actions,
          resources: [table.tableArn],
          conditions: {
            'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': keys },
            Null: { 'dynamodb:LeadingKeys': 'false' },
          },
        }),
      );
    }
    // Admins create mailbox sign-ins and end a suspended user's sessions.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['cognito-idp:AdminCreateUser', 'cognito-idp:AdminGetUser', 'cognito-idp:AdminUserGlobalSignOut'],
        resources: [userPool.userPoolArn],
      }),
    );
    // Parsed bodies are read; raw messages are signed for download with these credentials.
    fn.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['s3:GetObject'],
        resources: [bucket.arnForObjects('parsed/*'), bucket.arnForObjects(`${RAW_MAIL_PREFIX}*`)],
      }),
    );
    return fn;
  }

  private createHttpApi(
    fn: lambda.IFunction,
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
    const accessLogs = new logs.LogGroup(this, 'AccessLogs', {
      logGroupName: `/aws/vendedlogs/${HTTP_API_NAME}-access`,
      retention: ACCESS_LOG_RETENTION,
    });
    new apigw.HttpStage(this, 'DefaultStage', {
      httpApi: api,
      stageName: '$default',
      autoDeploy: true,
      throttle: THROTTLE,
      accessLogSettings: {
        destination: new apigw.LogGroupLogDestination(accessLogs),
        format: AccessLogFormat.custom(JSON.stringify(ACCESS_LOG_FORMAT)),
      },
    });
    api.addRoutes({
      path: '/api/{proxy+}',
      // Every route needs the JWT authorizer; the function answers unknown routes with 404.
      methods: [
        apigw.HttpMethod.GET,
        apigw.HttpMethod.POST,
        apigw.HttpMethod.PUT,
        apigw.HttpMethod.PATCH,
        apigw.HttpMethod.DELETE,
      ],
      integration: new HttpLambdaIntegration('ApiIntegration', fn),
    });
    return api;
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
