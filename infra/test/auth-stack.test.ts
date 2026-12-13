import { App, Stack } from 'aws-cdk-lib';
import { Annotations, Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as sns from 'aws-cdk-lib/aws-sns';
import { describe, expect, it } from 'vitest';
import { AuthStack } from '../lib/auth-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

const MAIL_FROM = 'no-reply@example.net';

function build(mailFrom: string | undefined): AuthStack {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  const alarmTopic = new sns.Topic(support, 'Alarms');
  return new AuthStack(app, 'TestAuth', { env: ENV, table, alarmTopic, mailFrom });
}

function synth(mailFrom: string | undefined = MAIL_FROM): Template {
  return Template.fromStack(build(mailFrom));
}

type Statement = { Action: string | string[]; Resource: unknown };

describe('AuthStack user pool', () => {
  it('is a Lite pool where only an admin creates users, who sign in by email', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      UserPoolName: 'aws-serverless-mail-users',
      UserPoolTier: 'LITE',
      UsernameAttributes: ['email'],
      UsernameConfiguration: { CaseSensitive: false },
      AdminCreateUserConfig: { AllowAdminCreateUserOnly: true },
      DeletionProtection: 'ACTIVE',
    });
  });

  it('keeps email and custom:domain immutable, because the sign-in guard trusts them', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      Schema: Match.arrayWith([
        Match.objectLike({ Name: 'email', Required: true, Mutable: false }),
        Match.objectLike({ Name: 'domain', AttributeDataType: 'String', Mutable: false }),
      ]),
    });
  });

  it('requires TOTP for everyone, never SMS, and recovers accounts by email only', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      // ON: Cognito itself makes every user set up TOTP at sign-in, so no
      // account, admin or not, gets tokens with a password alone (#49).
      MfaConfiguration: 'ON',
      EnabledMfas: ['SOFTWARE_TOKEN_MFA'],
      AccountRecoverySetting: { RecoveryMechanisms: [{ Name: 'verified_email', Priority: 1 }] },
      Policies: {
        PasswordPolicy: Match.objectLike({ MinimumLength: 12, TemporaryPasswordValidityDays: 3 }),
      },
    });
  });

  it('is retained when the stack goes, and the stack has termination protection', () => {
    const stack = build(MAIL_FROM);

    Template.fromStack(stack).hasResource('AWS::Cognito::UserPool', { DeletionPolicy: 'Retain' });
    expect(stack.terminationProtection).toBe(true);
  });

  it('invites by email with the username and the temporary password', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      AdminCreateUserConfig: {
        InviteMessageTemplate: {
          EmailMessage: Match.stringLikeRegexp('\\{username\\}[\\s\\S]*\\{####\\}'),
        },
      },
    });
  });

  it('sends mail through SES from the configured address on its verified domain', () => {
    const template = synth('no-reply@example.net');

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      EmailConfiguration: {
        EmailSendingAccount: 'DEVELOPER',
        From: Match.stringLikeRegexp('no-reply@example\\.net'),
        SourceArn: Match.objectLike({
          'Fn::Join': ['', Match.arrayWith([Match.stringLikeRegexp(':identity/example\\.net$')])],
        }),
      },
    });
  });

  it('falls back to the Cognito sender with a synth warning when no address is set', () => {
    const stack = build(undefined);

    Template.fromStack(stack).hasResourceProperties('AWS::Cognito::UserPool', {
      EmailConfiguration: { EmailSendingAccount: 'COGNITO_DEFAULT' },
    });
    Annotations.fromStack(stack).hasWarning('*', Match.stringLikeRegexp('authMailFrom'));
  });
});

describe('AuthStack app client', () => {
  it('is a public SRP client with no OAuth and no user enumeration', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPoolClient', {
      ClientName: 'aws-serverless-mail-web',
      GenerateSecret: false,
      ExplicitAuthFlows: ['ALLOW_USER_SRP_AUTH', 'ALLOW_REFRESH_TOKEN_AUTH'],
      AllowedOAuthFlowsUserPoolClient: false,
      PreventUserExistenceErrors: 'ENABLED',
      EnableTokenRevocation: true,
    });
  });

  it('issues 15-minute tokens, since the API cannot revoke an access token', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPoolClient', {
      AccessTokenValidity: 15,
      IdTokenValidity: 15,
      TokenValidityUnits: Match.objectLike({ AccessToken: 'minutes', IdToken: 'minutes' }),
    });
  });

  it('cannot write custom:domain, and may write email only because Cognito requires it (it is immutable)', () => {
    const template = synth();

    const clients = Object.values(template.findResources('AWS::Cognito::UserPoolClient'));
    expect(clients).toHaveLength(1);
    const writable = clients[0]?.Properties.WriteAttributes as string[];
    // CreateUserPoolClient rejects a client that cannot write a required attribute.
    expect(writable).toContain('email');
    expect(writable).not.toContain('custom:domain');
    expect(writable).not.toContain('email_verified');
  });
});

describe('AuthStack sign-in guard', () => {
  it('runs as the V1 pre token generation trigger', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      LambdaConfig: { PreTokenGeneration: Match.anyValue() },
    });
    const [pool] = Object.values(template.findResources('AWS::Cognito::UserPool'));
    expect(pool?.Properties.LambdaConfig.PreAuthentication).toBeUndefined();
    expect(pool?.Properties.LambdaConfig.PreTokenGenerationConfig).toBeUndefined();
  });

  it('is a small arm64 Go function that times out before Cognito does', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-signin-guard',
      Runtime: 'provided.al2023',
      Architectures: ['arm64'],
      Timeout: 4,
      Environment: { Variables: { TABLE_NAME: Match.anyValue() } },
    });
  });

  it('may be invoked only by this user pool', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Permission', {
      Action: 'lambda:InvokeFunction',
      Principal: 'cognito-idp.amazonaws.com',
      SourceArn: { 'Fn::GetAtt': [Match.stringLikeRegexp('^UserPool'), 'Arn'] },
    });
  });

  it('may only read single items from the table itself, not its indexes', () => {
    const template = synth();

    const statements = Object.values(template.findResources('AWS::IAM::Policy'))
      .filter((p) => JSON.stringify(p.Properties.Roles).includes('SignInGuard'))
      .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
    expect(statements).toHaveLength(1);
    expect(statements[0]?.Action).toBe('dynamodb:GetItem');
    expect(JSON.stringify(statements[0]?.Resource)).not.toContain('index');
  });

  it('keeps its logs, the record of denied sign-ins, for three months', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/lambda/aws-serverless-mail-signin-guard',
      RetentionInDays: 90,
    });
  });

  it('alarms on errors that are not denials, and on throttles, since either locks everyone out', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Logs::MetricFilter', {
      FilterPattern: '{ $.msg = "sign-in denied" }',
      MetricTransformations: [Match.objectLike({ MetricName: 'SignInDenials', MetricNamespace: 'aws-serverless-mail' })],
    });
    template.resourceCountIs('AWS::CloudWatch::Alarm', 2);
    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-signin-guard-failed',
      Metrics: Match.arrayWith([
        Match.objectLike({ Expression: 'FILL(errors, 0) - FILL(denials, 0)' }),
        Match.objectLike({ Id: 'errors', MetricStat: Match.objectLike({ Metric: Match.objectLike({ MetricName: 'Errors' }) }) }),
        Match.objectLike({
          Id: 'denials',
          MetricStat: Match.objectLike({
            Metric: Match.objectLike({ MetricName: 'SignInDenials', Namespace: 'aws-serverless-mail' }),
          }),
        }),
      ]),
      AlarmActions: Match.anyValue(),
    });
    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      MetricName: 'Throttles',
      AlarmActions: Match.anyValue(),
    });
  });

  it('exports the pool and client IDs for the web app', () => {
    const template = synth();

    template.hasOutput('UserPoolId', {});
    template.hasOutput('UserPoolClientId', {});
  });
});
