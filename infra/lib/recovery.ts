import { Duration, type Stack } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import type * as cognito from 'aws-cdk-lib/aws-cognito';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import type * as sns from 'aws-cdk-lib/aws-sns';
import { alarmOnErrors } from './alarms';
import { PROJECT_NAME } from './config';
import { goFunction } from './go-code';
import { RECOVERY_FUNCTION_NAME } from './names';
import { grantScopedWrites, type ScopedWrite } from './table-grants';

const RECOVERY_MEMORY_MB = 256;
/** A public answer takes at least 3 s on purpose (backend/cmd/recovery). */
const RECOVERY_TIMEOUT = Duration.seconds(10);
/**
 * Anyone on the internet can call the public routes, and few people forget a
 * password in the same second. The limit is for everybody together: at worst,
 * someone who uses it up keeps others from recovering, and from nothing else.
 */
const PUBLIC_THROTTLE = { ThrottlingRateLimit: 1, ThrottlingBurstLimit: 5 };
const FAILURES_PERIOD = Duration.minutes(5);

/**
 * All the table access there is, reads included: this is the one function that
 * serves people who are not signed in, so it can read no mail (USR#) and no
 * audit log. MBX# finds the sign-in of an address, SUB# its principal, and
 * DOM# tells a hosted address from an outside one.
 */
const RECOVERY_ACCESS: readonly ScopedWrite[] = [
  { keys: ['MBX#*', 'SUB#*', 'DOM#*', 'RCV#*'], actions: ['dynamodb:GetItem'] },
  // The recovery address and the codes for a forgotten password.
  { keys: ['RCV#*'], actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'] },
  // A new password turns off notifications on every device (#28).
  { keys: ['PUSH#*'], actions: ['dynamodb:DeleteItem'] },
  // The daily counts of confirmation codes and of reset codes.
  { keys: ['RCVA#*', 'RCVP#*'], actions: ['dynamodb:UpdateItem'] },
  { keys: ['AUD#*'], actions: ['dynamodb:PutItem'] },
  // The user is still active when the code is used.
  { keys: ['SUB#*'], actions: ['dynamodb:ConditionCheckItem'] },
];

const SETTINGS_PATH = '/api/settings/recovery';
const SETTINGS_ROUTES = [
  { path: SETTINGS_PATH, method: apigw.HttpMethod.GET },
  { path: SETTINGS_PATH, method: apigw.HttpMethod.PUT },
  { path: SETTINGS_PATH, method: apigw.HttpMethod.DELETE },
  { path: `${SETTINGS_PATH}/verify`, method: apigw.HttpMethod.POST },
] as const;
const PUBLIC_PATHS = ['/api/recovery/code', '/api/recovery/password'] as const;

export interface RecoveryProps {
  readonly table: dynamodb.ITable;
  readonly userPool: cognito.IUserPool;
  readonly userPoolClient: cognito.IUserPoolClient;
  readonly alarmTopic: sns.ITopic;
  /** The platform address the codes and notices come from. */
  readonly noticeFrom: string;
  readonly httpApi: apigw.HttpApi;
  readonly stage: apigw.HttpStage;
}

/**
 * Password recovery (#114, ADR-017): a function of its own for the settings of
 * a user's recovery address, and for the only two routes without the JWT
 * authorizer, where someone who forgot the password asks for a code and takes
 * it for a temporary password.
 */
export function createRecovery(stack: Stack, props: RecoveryProps): lambda.Function {
  const { table, userPool, userPoolClient, alarmTopic, noticeFrom, httpApi, stage } = props;
  const fn = goFunction(stack, 'RecoveryFunction', RECOVERY_FUNCTION_NAME, 'recovery', {
    description: 'Password recovery: the recovery address in the settings, and codes for a forgotten password',
    memorySize: RECOVERY_MEMORY_MB,
    timeout: RECOVERY_TIMEOUT,
    environment: {
      TABLE_NAME: table.tableName,
      USER_POOL_ID: userPool.userPoolId,
      CLIENT_ID: userPoolClient.userPoolClientId,
      NOTICE_FROM: noticeFrom,
    },
  });
  grantScopedWrites(fn, table, RECOVERY_ACCESS);
  // Not AdminDeleteSoftwareToken: whoever recovers a password still needs the authenticator app.
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['cognito-idp:AdminSetUserPassword', 'cognito-idp:AdminUserGlobalSignOut'],
      resources: [userPool.userPoolArn],
    }),
  );
  // As for the domain checker's notices: the sender address is the limit (ADR-012).
  fn.addToRolePolicy(
    new iam.PolicyStatement({
      actions: ['ses:SendEmail'],
      resources: [stack.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' })],
      conditions: { StringEquals: { 'ses:FromAddress': noticeFrom } },
    }),
  );
  addRoutes(httpApi, stage, new HttpLambdaIntegration('RecoveryIntegration', fn));
  alarmOnErrors(stack, fn, RECOVERY_FUNCTION_NAME, alarmTopic, 'forgotten passwords cannot be recovered');
  alarmOnFailures(stack, fn, alarmTopic);
  return fn;
}

function addRoutes(httpApi: apigw.HttpApi, stage: apigw.HttpStage, integration: HttpLambdaIntegration): void {
  for (const { path, method } of SETTINGS_ROUTES) {
    httpApi.addRoutes({ path, methods: [method], integration });
  }
  const cfnStage = stage.node.defaultChild as apigw.CfnStage;
  cfnStage.routeSettings = Object.fromEntries(PUBLIC_PATHS.map((path) => [`${apigw.HttpMethod.POST} ${path}`, PUBLIC_THROTTLE]));
  for (const path of PUBLIC_PATHS) {
    const routes = httpApi.addRoutes({
      path,
      methods: [apigw.HttpMethod.POST],
      integration,
      authorizer: new apigw.HttpNoneAuthorizer(),
    });
    // API Gateway refuses settings for a route it does not have yet.
    for (const route of routes) {
      cfnStage.node.addDependency(route);
    }
  }
}

/**
 * A code that could not be sent answers like one that was, so that the answer
 * does not tell whether the account exists. The log says so, and this alarm
 * reads it there.
 */
function alarmOnFailures(stack: Stack, fn: lambda.Function, alarmTopic: sns.ITopic): void {
  const failures = new logs.MetricFilter(stack, 'RecoveryFailures', {
    logGroup: fn.logGroup,
    metricNamespace: PROJECT_NAME,
    metricName: 'RecoveryFailures',
    filterPattern: logs.FilterPattern.stringValue('$.level', '=', 'ERROR'),
    metricValue: '1',
  });
  const alarm = failures.metric({ period: FAILURES_PERIOD, statistic: 'Sum' }).createAlarm(stack, 'RecoveryFailuresAlarm', {
    alarmName: `${RECOVERY_FUNCTION_NAME}-failures`,
    alarmDescription: 'Password recovery failed for someone, who was not told so. Check the errors in its logs.',
    threshold: 1,
    evaluationPeriods: 1,
    comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
    treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
  });
  alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
}
