import { Annotations, CfnOutput, Duration, RemovalPolicy, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as cloudwatchActions from 'aws-cdk-lib/aws-cloudwatch-actions';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import type * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import type * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import type * as sns from 'aws-cdk-lib/aws-sns';
import type { Construct } from 'constructs';
import { PROJECT_NAME, REGION } from './config';
import { goFunction } from './go-code';
import { SIGNIN_GUARD_FUNCTION_NAME, USER_POOL_CLIENT_NAME, USER_POOL_NAME } from './names';

/** Under Cognito's 5-second limit, so a slow call ends as a Lambda error we can count. */
const GUARD_TIMEOUT = Duration.seconds(4);
/** Denials are the audit trail of blocked sign-ins. */
const GUARD_LOG_RETENTION = logs.RetentionDays.THREE_MONTHS;
const GUARD_MEMORY_MB = 256;
const MIN_PASSWORD_LENGTH = 12;
const TEMP_PASSWORD_VALIDITY = Duration.days(3);
/** The longest a domain name can be. */
const MAX_DOMAIN_LENGTH = 253;
/** API Gateway cannot revoke an access token, so a sign-out leaves it valid until it expires. */
const ACCESS_TOKEN_VALIDITY = Duration.minutes(15);
/** The guard runs again on every refresh; a global sign-out revokes refresh tokens at once. */
const REFRESH_TOKEN_VALIDITY = Duration.days(7);
const ALARM_PERIOD = Duration.minutes(5);
const SENDER_NAME = 'Webmail';
/** The log message of auth.SignInGuard for every token it refuses. */
const DENIED_MESSAGE = 'sign-in denied';

export interface AuthStackProps extends StackProps {
  readonly table: dynamodb.ITable;
  readonly alarmTopic: sns.ITopic;
  /** Sender of invitations, on an SES-verified domain. Unset: the Cognito sender. */
  readonly mailFrom: string | undefined;
}

/**
 * Sign-in (architecture section 7): a Lite user pool where only mailctl
 * creates users, a public SRP client for the web app, and the sign-in guard
 * (pre token generation V1), which denies tokens to suspended or unknown
 * principals on every sign-in and refresh.
 */
export class AuthStack extends Stack {
  readonly userPool: cognito.UserPool;
  readonly userPoolClient: cognito.UserPoolClient;

  constructor(scope: Construct, id: string, props: AuthStackProps) {
    // Deleting this stack would orphan every sign-in, so it is protected like MailData.
    super(scope, id, { ...props, terminationProtection: true });
    const guard = this.createGuard(props.table, props.alarmTopic);
    this.userPool = this.createUserPool(guard, props.mailFrom);
    this.userPoolClient = this.createClient(this.userPool);
    new CfnOutput(this, 'UserPoolId', { value: this.userPool.userPoolId });
    new CfnOutput(this, 'UserPoolClientId', { value: this.userPoolClient.userPoolClientId });
  }

  private createUserPool(guard: lambda.IFunction, mailFrom: string | undefined): cognito.UserPool {
    return new cognito.UserPool(this, 'UserPool', {
      userPoolName: USER_POOL_NAME,
      featurePlan: cognito.FeaturePlan.LITE,
      selfSignUpEnabled: false,
      signInAliases: { email: true },
      signInCaseSensitive: false,
      standardAttributes: { email: { required: true, mutable: false } },
      // The guard compares this with the principal's domain.
      customAttributes: {
        domain: new cognito.StringAttribute({ minLen: 1, maxLen: MAX_DOMAIN_LENGTH, mutable: false }),
      },
      // Everyone must use TOTP (#49, owner's decision): Cognito makes users set it
      // up at their first sign-in (the web app handles that step), so no account
      // gets tokens with a password alone and new admins are never locked out.
      mfa: cognito.Mfa.REQUIRED,
      mfaSecondFactor: { sms: false, otp: true },
      passwordPolicy: {
        minLength: MIN_PASSWORD_LENGTH,
        requireLowercase: true,
        requireUppercase: true,
        requireDigits: true,
        requireSymbols: false,
        tempPasswordValidity: TEMP_PASSWORD_VALIDITY,
      },
      accountRecovery: cognito.AccountRecovery.EMAIL_ONLY,
      userInvitation: {
        emailSubject: 'Your webmail account',
        emailBody:
          '<p>Your webmail account is ready.</p>' +
          '<p>User name: {username}<br>Temporary password: {####}</p>' +
          `<p>Sign in and choose a new password within ${TEMP_PASSWORD_VALIDITY.toDays()} days.</p>`,
      },
      email: this.emailSettings(mailFrom),
      lambdaTriggers: { preTokenGeneration: guard },
      deletionProtection: true,
      removalPolicy: RemovalPolicy.RETAIN,
    });
  }

  private emailSettings(mailFrom: string | undefined): cognito.UserPoolEmail {
    if (!mailFrom) {
      Annotations.of(this).addWarningV2(
        `${PROJECT_NAME}:authMailFrom`,
        'Context "authMailFrom" is not set: Cognito sends invitations from its own address, at most 50 a day.',
      );
      return cognito.UserPoolEmail.withCognito();
    }
    return cognito.UserPoolEmail.withSES({
      fromEmail: mailFrom,
      fromName: SENDER_NAME,
      sesRegion: REGION,
      sesVerifiedDomain: mailFrom.slice(mailFrom.indexOf('@') + 1),
    });
  }

  private createClient(pool: cognito.UserPool): cognito.UserPoolClient {
    return pool.addClient('WebClient', {
      userPoolClientName: USER_POOL_CLIENT_NAME,
      authFlows: { userSrp: true },
      generateSecret: false,
      disableOAuth: true,
      preventUserExistenceErrors: true,
      enableTokenRevocation: true,
      accessTokenValidity: ACCESS_TOKEN_VALIDITY,
      idTokenValidity: ACCESS_TOKEN_VALIDITY,
      refreshTokenValidity: REFRESH_TOKEN_VALIDITY,
      // Cognito requires every required attribute to be writable, so email is
      // listed; it is immutable and sign-up is off, so nobody can change it.
      // Never custom:domain: the guard and the API trust it.
      writeAttributes: new cognito.ClientAttributes().withStandardAttributes({ email: true, fullname: true }),
    });
  }

  private createGuard(table: dynamodb.ITable, alarmTopic: sns.ITopic): lambda.Function {
    const fn = goFunction(this, 'SignInGuard', SIGNIN_GUARD_FUNCTION_NAME, 'signin-guard', {
      description: 'Denies Cognito tokens to suspended or unknown principals (pre token generation)',
      memorySize: GUARD_MEMORY_MB,
      timeout: GUARD_TIMEOUT,
      environment: { TABLE_NAME: table.tableName },
      logRetention: GUARD_LOG_RETENTION,
    });
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['dynamodb:GetItem'], resources: [table.tableArn] }));
    this.createGuardAlarms(fn, alarmTopic);
    return fn;
  }

  /**
   * A denied sign-in is a function error by design, so Errors alone would fire
   * for every suspended user. Errors minus logged denials counts the real
   * failures: table reads, timeouts, crashes and init errors. Throttles are
   * not errors, so they get their own alarm. Each one locks everyone out.
   */
  private createGuardAlarms(fn: lambda.Function, alarmTopic: sns.ITopic): void {
    const denials = new logs.MetricFilter(this, 'GuardDenials', {
      logGroup: fn.logGroup,
      metricNamespace: PROJECT_NAME,
      metricName: 'SignInDenials',
      filterPattern: logs.FilterPattern.stringValue('$.msg', '=', DENIED_MESSAGE),
      metricValue: '1',
    });
    const failures = new cloudwatch.MathExpression({
      expression: 'FILL(errors, 0) - FILL(denials, 0)',
      label: 'Sign-in guard failures',
      period: ALARM_PERIOD,
      usingMetrics: {
        errors: fn.metricErrors({ statistic: 'Sum' }),
        denials: denials.metric({ statistic: 'Sum' }),
      },
    });
    const alarmOptions = {
      threshold: 1,
      evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    };
    const alarms = [
      failures.createAlarm(this, 'GuardFailedAlarm', {
        ...alarmOptions,
        alarmName: `${SIGNIN_GUARD_FUNCTION_NAME}-failed`,
        alarmDescription: 'The sign-in guard failed (table read, timeout or crash), so sign-ins fail. Check its logs.',
      }),
      fn.metricThrottles({ period: ALARM_PERIOD, statistic: 'Sum' }).createAlarm(this, 'GuardThrottledAlarm', {
        ...alarmOptions,
        alarmName: `${SIGNIN_GUARD_FUNCTION_NAME}-throttled`,
        alarmDescription: 'The sign-in guard was throttled, so sign-ins fail. Check the Lambda concurrency quota (#3).',
      }),
    ];
    for (const alarm of alarms) {
      alarm.addAlarmAction(new cloudwatchActions.SnsAction(alarmTopic));
    }
  }
}
