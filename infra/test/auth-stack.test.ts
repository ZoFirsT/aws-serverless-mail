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

  it('offers TOTP but never SMS, and recovers accounts by email only', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Cognito::UserPool', {
      MfaConfiguration: 'OPTIONAL',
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

  it('cannot write email or custom:domain', () => {
    const template = synth();

    const clients = Object.values(template.findResources('AWS::Cognito::UserPoolClient'));
    expect(clients).toHaveLength(1);
    const writable = clients[0]?.Properties.WriteAttributes as string[];
    expect(writable.length).toBeGreaterThan(0);
    expect(writable).not.toContain('email');
    expect(writable).not.toContain('custom:domain');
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

  it('is a small arm64 Go function inside the Cognito time limit', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-signin-guard',
      Runtime: 'provided.al2023',
      Architectures: ['arm64'],
      Timeout: 5,
      Environment: { Variables: { TABLE_NAME: Match.anyValue() } },
    });
  });

  it('may be invoked only by this user pool', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Permission', {
      Action: 'lambda:InvokeFunction',
      Principal: 'cognito-idp.amazonaws.com',
      SourceArn: Match.anyValue(),
    });
  });

  it('may only read single items from the table', () => {
    const template = synth();

    const statements = Object.values(template.findResources('AWS::IAM::Policy')).flatMap(
      (p) => p.Properties.PolicyDocument.Statement as Statement[],
    );
    const actions = statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action]));
    expect(actions).toEqual(['dynamodb:GetItem']);
  });

  it('alarms when the check fails or the function is throttled, since that locks everyone out', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Logs::MetricFilter', {
      FilterPattern: Match.stringLikeRegexp('sign-in check failed'),
    });
    template.resourceCountIs('AWS::CloudWatch::Alarm', 2);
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
