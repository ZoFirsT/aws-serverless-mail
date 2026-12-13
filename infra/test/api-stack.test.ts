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

type Statement = { Action: string | string[]; Resource: unknown };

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

  it('may only read: items and queries on the table, parsed and raw mail in the bucket', () => {
    const template = synth();

    const statements = apiStatements(template);
    const actions = statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action])).sort();
    expect(actions).toEqual(['dynamodb:GetItem', 'dynamodb:Query', 's3:GetObject']);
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
      JwtConfiguration: { Audience: [Match.anyValue()], Issuer: Match.anyValue() },
    });
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', {
      RouteKey: 'GET /api/{proxy+}',
      AuthorizationType: 'JWT',
      AuthorizerId: Match.anyValue(),
    });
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

  it('throttles the default stage', () => {
    const template = synth();

    template.hasResourceProperties('AWS::ApiGatewayV2::Stage', {
      StageName: '$default',
      AutoDeploy: true,
      DefaultRouteSettings: { ThrottlingRateLimit: Match.anyValue(), ThrottlingBurstLimit: Match.anyValue() },
    });
  });

  it('alarms on server errors', () => {
    const template = synth();

    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      MetricName: '5xx',
      Namespace: 'AWS/ApiGateway',
      AlarmActions: Match.anyValue(),
    });
  });

  it('exports the API URL', () => {
    synth().hasOutput('ApiUrl', {});
  });
});
