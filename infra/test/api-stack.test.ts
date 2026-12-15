import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
import { describe, expect, it } from 'vitest';
import { ApiStack } from '../lib/api-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(): Template {
  // Skip Go bundling in unit tests; `cdk synth` bundles for real.
  const app = new App({ context: { 'aws:cdk:bundling-stacks': [] } });
  const support = new Stack(app, 'Support', { env: ENV });
  const table = new dynamodb.Table(support, 'Table', {
    tableName: 'aws-serverless-mail-data',
    partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
  });
  const bucket = new s3.Bucket(support, 'Bucket', { bucketName: 'aws-serverless-mail-store-123456789012-ap-southeast-1' });
  const userPool = new cognito.UserPool(support, 'Pool');
  const userPoolClient = userPool.addClient('Client');
  const alarmTopic = new sns.Topic(support, 'Alarms');
  return Template.fromStack(
    new ApiStack(app, 'TestApi', { env: ENV, table, bucket, userPool, userPoolClient, alarmTopic }),
  );
}

type Statement = { Action: string | string[]; Resource: unknown; Condition?: unknown };

function apiStatements(template: Template): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes('ApiFunction'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

describe('ApiStack function', () => {
  it('is an arm64 Go function that knows its table, bucket, pool and client', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-api',
      Runtime: 'provided.al2023',
      Architectures: ['arm64'],
      Environment: {
        Variables: {
          TABLE_NAME: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
          USER_POOL_ID: Match.anyValue(),
          CLIENT_ID: Match.anyValue(),
        },
      },
    });
  });

  it('reads the table and mail, and writes only the admin items, each limited by partition', () => {
    const template = synth();

    const statements = apiStatements(template);
    const actions = [...new Set(statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action])))].sort();
    expect(actions).toEqual([
      'cognito-idp:AdminCreateUser',
      'cognito-idp:AdminGetUser',
      'cognito-idp:AdminUserGlobalSignOut',
      'dynamodb:BatchGetItem',
      'dynamodb:ConditionCheckItem',
      'dynamodb:DeleteItem',
      'dynamodb:GetItem',
      'dynamodb:PutItem',
      'dynamodb:Query',
      'dynamodb:UpdateItem',
      's3:GetObject',
    ]);
    // Each write is limited by partition key: DOM# (domain status) is only checked,
    // and the audit log is append-only.
    const writes = statements
      .filter((s) => s.Condition !== undefined)
      .map((s) => ({ actions: [s.Action].flat().sort(), condition: s.Condition }));
    const scoped = (keys: string[]) => ({
      'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': keys },
      Null: { 'dynamodb:LeadingKeys': 'false' },
    });
    expect(writes).toEqual([
      { actions: ['dynamodb:DeleteItem', 'dynamodb:PutItem'], condition: scoped(['ADDR#*', 'ALS#*']) },
      { actions: ['dynamodb:PutItem'], condition: scoped(['AUD#*']) },
      { actions: ['dynamodb:ConditionCheckItem'], condition: scoped(['DOM#*']) },
      // Mailboxes: the directory entry, #STATE (quota, sign-in) and folders.
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], condition: scoped(['MBX#*', 'USR#*']) },
      // Principals: role and status only change, never appear or vanish.
      { actions: ['dynamodb:UpdateItem'], condition: scoped(['SUB#*']) },
    ]);
    const unscoped = statements.filter((s) => s.Condition === undefined).flatMap((s) => [s.Action].flat());
    const reads = ['dynamodb:GetItem', 'dynamodb:BatchGetItem', 'dynamodb:Query', 's3:GetObject'];
    expect(unscoped.filter((a) => !reads.includes(a) && !a.startsWith('cognito-idp:'))).toEqual([]);
    // Cognito: only the project's user pool.
    const idp = statements.find((s) => [s.Action].flat().some((a) => a.startsWith('cognito-idp:')));
    expect(JSON.stringify(idp?.Resource)).toMatch(/Pool[0-9A-F]+Arn/);
    expect(idp?.Resource).not.toBe('*');
    const s3 = statements.find((s) => s.Action === 's3:GetObject');
    const resources = JSON.stringify(s3?.Resource);
    expect(resources).toContain('/parsed/*');
    expect(resources).toContain('/inbound/*');
    expect(resources).not.toMatch(/"\/\*"|sent\/|tmp\//);
  });
});

describe('ApiStack HTTP API', () => {
  it('routes /api/* to the function behind the Cognito JWT authorizer', () => {
    const template = synth();

    template.hasResourceProperties('AWS::ApiGatewayV2::Api', { Name: 'aws-serverless-mail-api', ProtocolType: 'HTTP' });
    template.hasResourceProperties('AWS::ApiGatewayV2::Authorizer', {
      AuthorizerType: 'JWT',
      IdentitySource: ['$request.header.Authorization'],
      JwtConfiguration: {
        Audience: [{ 'Fn::ImportValue': Match.stringLikeRegexp('^Support:.*PoolClient') }],
        Issuer: { 'Fn::Join': Match.anyValue() },
      },
    });
    const issuer = JSON.stringify(template.findResources('AWS::ApiGatewayV2::Authorizer'));
    expect(issuer).toMatch(/cognito-idp\.ap-southeast-1\.amazonaws\.com\//);
    expect(issuer).toMatch(/Support:ExportsOutputRefPool/);
    for (const method of ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']) {
      template.hasResourceProperties('AWS::ApiGatewayV2::Route', {
        RouteKey: `${method} /api/{proxy+}`,
        AuthorizationType: 'JWT',
        AuthorizerId: Match.anyValue(),
      });
    }
    template.hasResourceProperties('AWS::ApiGatewayV2::Integration', {
      IntegrationType: 'AWS_PROXY',
      PayloadFormatVersion: '2.0',
    });
  });

  it('has no route without the authorizer', () => {
    const template = synth();

    const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'));
    expect(routes.length).toBeGreaterThan(0);
    for (const route of routes) {
      expect(route.Properties.AuthorizationType).toBe('JWT');
    }
  });

  it('has one stage, $default, throttled to fit the Lambda quota', () => {
    const template = synth();

    template.resourceCountIs('AWS::ApiGatewayV2::Stage', 1);
    template.hasResourceProperties('AWS::ApiGatewayV2::Stage', {
      StageName: '$default',
      AutoDeploy: true,
      DefaultRouteSettings: { ThrottlingRateLimit: 10, ThrottlingBurstLimit: 20 },
    });
  });

  it('logs every request, including rejected ones, without emails, tokens or query strings', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/vendedlogs/aws-serverless-mail-api-access',
      RetentionInDays: 90,
    });
    const stage = Object.values(template.findResources('AWS::ApiGatewayV2::Stage'))[0];
    const format = JSON.parse(stage?.Properties.AccessLogSettings.Format as string) as Record<string, string>;
    expect(Object.values(format)).toEqual(
      expect.arrayContaining(['$context.requestId', '$context.status', '$context.authorizer.claims.sub', '$context.authorizer.error']),
    );
    expect(JSON.stringify(format)).not.toMatch(/email|header|querystring|path/i);
  });

  it('keeps 14 days of function logs', () => {
    synth().hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/lambda/aws-serverless-mail-api',
      RetentionInDays: 14,
    });
  });

  it('alarms on server errors', () => {
    const template = synth();

    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-api-5xx',
      MetricName: '5xx',
      Namespace: 'AWS/ApiGateway',
      AlarmActions: Match.anyValue(),
    });
  });

  it('exports the API URL', () => {
    synth().hasOutput('ApiUrl', {});
  });
});
