import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { describe, expect, it } from 'vitest';
import { ApiStack } from '../lib/api-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(noticeFrom: string | null = 'noreply@example.net'): Template {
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
  const outboundQueue = new sqs.Queue(support, 'Outbound', { queueName: 'aws-serverless-mail-outbound' });
  return Template.fromStack(
    new ApiStack(app, 'TestApi', { env: ENV, table, bucket, userPool, userPoolClient, alarmTopic, outboundQueue, pushPublicKey: 'public-key', noticeFrom: noticeFrom ?? undefined }),
  );
}

type Statement = { Effect: string; Action: string | string[]; Resource: unknown; Condition?: unknown };
type FunctionId =
  | 'TrashPurgerFunction'
  | 'JanitorFunction'
  | 'ApiFunction'
  | 'AdminUsersFunction'
  | 'AdminDomainsFunction'
  | 'SubmitFunction'
  | 'MailboxFunction'
  | 'DomainCheckerFunction'
  | 'RecoveryFunction';

function statementsOf(template: Template, fn: FunctionId): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(`${fn}ServiceRole`))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const actionsOf = (s: Statement): string[] => [s.Action].flat();
const TABLE_READS = ['dynamodb:BatchGetItem', 'dynamodb:GetItem', 'dynamodb:Query'];

/** The table's ARN, as the function's read statement names it. */
function tableArn(statements: Statement[]): unknown {
  return statements.find((s) => actionsOf(s).includes('dynamodb:GetItem'))?.Resource;
}

/** Writes limited by partition, sorted so the order of statements does not matter. */
function scopedWrites(statements: Statement[]): { actions: string[]; keys: unknown; resource: unknown; effect: string }[] {
  const conditioned = statements.filter((s) => s.Condition !== undefined);
  // A conditioned statement is DynamoDB-only or SES-only, so neither helper can miss a mixed one.
  for (const s of conditioned) {
    const services = new Set(actionsOf(s).map((a) => a.split(':')[0]));
    expect(services.size).toBe(1);
  }
  return conditioned
    // A scan is no write and has no partition to limit; its own tests check its condition.
    .filter((s) => actionsOf(s)[0]?.startsWith('dynamodb:') && actionsOf(s).join() !== 'dynamodb:Scan')
    .map((s) => {
      const condition = s.Condition as Record<string, Record<string, unknown>>;
      expect(condition.Null).toEqual({ 'dynamodb:LeadingKeys': 'false' });
      expect(Object.keys(condition).sort()).toEqual(['ForAllValues:StringLike', 'Null']);
      return {
        actions: actionsOf(s).sort(),
        keys: condition['ForAllValues:StringLike']?.['dynamodb:LeadingKeys'],
        resource: s.Resource,
        effect: s.Effect,
      };
    })
    .sort((x, y) => JSON.stringify(x).localeCompare(JSON.stringify(y)));
}

function expectScopedWrites(fn: FunctionId, want: { actions: string[]; keys: string[] }[]): void {
  const statements = statementsOf(synth(), fn);
  const table = tableArn(statements);
  const expected = want
    .map((w) => ({ actions: [...w.actions].sort(), keys: w.keys, resource: table, effect: 'Allow' }))
    .sort((x, y) => JSON.stringify(x).localeCompare(JSON.stringify(y)));
  expect(scopedWrites(statements)).toEqual(expected);
}

/** Actions granted without a partition condition. */
function unscopedActions(fn: FunctionId): string[] {
  return statementsOf(synth(), fn)
    .filter((s) => s.Effect === 'Allow' && s.Condition === undefined)
    .flatMap(actionsOf)
    .sort();
}

describe('ApiStack parameters', () => {
  it('names the parameter outside the reserved aws prefix', () => {
    const names = Object.values(synth().findResources('AWS::SSM::Parameter')).map((p) => String(p.Properties.Name));
    for (const name of names) {
      // SSM refuses names that begin with "aws" or "ssm", with or without a leading slash.
      expect(name.replace(/^\//, '').toLowerCase()).not.toMatch(/^(aws|ssm)/);
    }
  });

  it('keeps the HTTP API ID in Parameter Store for the dashboard', () => {
    synth().hasResourceProperties('AWS::SSM::Parameter', {
      Name: '/mail/aws-serverless-mail/http-api-id',
      Type: 'String',
      Value: { Ref: Match.stringLikeRegexp('^HttpApi') },
    });
  });
});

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

  it('queries the delta-sync index, and no other index (#75)', () => {
    const queries = statementsOf(synth(), 'ApiFunction').filter((s) => s.Action === 'dynamodb:Query')
    expect(queries).toHaveLength(1);
    expect(JSON.stringify(queries[0]?.Resource)).toMatch(/"\/index\/GSI2"\]\]\}$/);
  });

  it('has the memory and time to take a large attachment out of a message', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'aws-serverless-mail-api', MemorySize: 512, Timeout: 20 });
  });

  it('keeps attachments it takes out of messages, and only there', () => {
    const copies = statementsOf(synth(), 'ApiFunction').find((s) => actionsOf(s).includes('s3:PutObject'));
    expect(actionsOf(copies!).sort()).toEqual(['s3:GetObject', 's3:PutObject']);
    expect(JSON.stringify(copies?.Resource)).toMatch(/"\/tmp\/attachments\/\*"\]\]\}$/);
  });

  it('reads the table, the parsed and raw mail and delivery reports, and nothing else without a partition limit', () => {
    expect(unscopedActions('ApiFunction')).toEqual([...TABLE_READS, 'dynamodb:Query', 's3:GetObject', 's3:GetObject', 's3:PutObject'].sort());
    const s3 = statementsOf(synth(), 'ApiFunction').find((s) => s.Action === 's3:GetObject');
    const resources = JSON.stringify(s3?.Resource);
    expect(resources).toContain('/parsed/*');
    expect(resources).toContain('/inbound/*');
    // Sent copies and local copies of outbound mail point at the outbox.
    expect(resources).toContain('/outbound/*');
    // Delivery reports in the Inbox (#20).
    expect(resources).toContain('/dsn/*');
    // Drafts in the Drafts folder (#18).
    expect(resources).toContain('/drafts/*');
    expect(resources).not.toMatch(/"\/\*"|sent\/|tmp\//);
  });

  it('writes only aliases and the append-only audit log, and only checks domains and the acting admin', () => {
    expectScopedWrites('ApiFunction', [
      { actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'], keys: ['ADDR#*', 'ALS#*'] },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'] },
      { actions: ['dynamodb:ConditionCheckItem'], keys: ['DOM#*', 'SUB#*'] },
    ]);
  });
});

describe('ApiStack user-management function', () => {
  it('is its own arm64 Go function, without the mail bucket', () => {
    const template = synth();

    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-admin-users',
      Runtime: 'provided.al2023',
      Architectures: ['arm64'],
      Environment: { Variables: { TABLE_NAME: Match.anyValue(), USER_POOL_ID: Match.anyValue(), CLIENT_ID: Match.anyValue() } },
    });
    const fn = Object.values(template.findResources('AWS::Lambda::Function')).find(
      (f) => f.Properties.FunctionName === 'aws-serverless-mail-admin-users',
    );
    expect(Object.keys(fn?.Properties.Environment.Variables ?? {}).sort()).toEqual(['CLIENT_ID', 'TABLE_NAME', 'USER_POOL_ID']);
  });

  it('reads the table and manages users of the project pool only, and never reads mail', () => {
    expect(unscopedActions('AdminUsersFunction')).toEqual([
      'cognito-idp:AdminCreateUser',
      'cognito-idp:AdminDeleteSoftwareToken',
      'cognito-idp:AdminDeleteUser',
      'cognito-idp:AdminGetUser',
      'cognito-idp:AdminSetUserPassword',
      'cognito-idp:AdminUserGlobalSignOut',
      ...TABLE_READS,
    ]);
    const idp = statementsOf(synth(), 'AdminUsersFunction').filter((s) => actionsOf(s).some((a) => a.startsWith('cognito-idp:')));
    expect(idp).toHaveLength(1);
    expect(idp[0]?.Effect).toBe('Allow');
    expect(idp[0]?.Resource).toEqual({ 'Fn::ImportValue': expect.stringMatching(/^Support:ExportsOutputFnGetAttPool[0-9A-F]+Arn/) });
  });

  it('writes and deletes mailboxes and principals, each limited by partition, and only adds to the audit log and the list of deleted mailboxes', () => {
    expectScopedWrites('AdminUsersFunction', [
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['ADDR#*'] },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'] },
      { actions: ['dynamodb:ConditionCheckItem'], keys: ['DOM#*'] },
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['MBX#*', 'USR#*'] },
      { actions: ['dynamodb:ConditionCheckItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['SUB#*'] },
      // What a deleted mailbox left is erased by the trash purger (#183).
      { actions: ['dynamodb:PutItem'], keys: ['DELETED'] },
      // A reset by an admin forgets the recovery address (#114) and the devices (#28).
      { actions: ['dynamodb:DeleteItem'], keys: ['RCV#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['PUSH#*'] },
    ]);
  });

  it('keeps 14 days of logs', () => {
    synth().hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/lambda/aws-serverless-mail-admin-users',
      RetentionInDays: 14,
    });
  });
});

describe('ApiStack domain-management function', () => {
  it('is its own arm64 Go function, without the mail bucket', () => {
    const template = synth();

    const fn = Object.values(template.findResources('AWS::Lambda::Function')).find(
      (f) => f.Properties.FunctionName === 'aws-serverless-mail-admin-domains',
    );
    expect(fn?.Properties.Architectures).toEqual(['arm64']);
    expect(fn?.Properties.Runtime).toBe('provided.al2023');
    expect(Object.keys(fn?.Properties.Environment.Variables ?? {}).sort()).toEqual(['CLIENT_ID', 'TABLE_NAME', 'USER_POOL_ID']);
  });

  it('reads the table, and has no Cognito, mail or unconditioned SES access', () => {
    expect(unscopedActions('AdminDomainsFunction')).toEqual(TABLE_READS);
  });

  it('writes and deletes domains and their registry entries, and only adds to the audit log', () => {
    expectScopedWrites('AdminDomainsFunction', [
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['DOM#*'] },
      { actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'], keys: ['DOMAINS'] },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'] },
      { actions: ['dynamodb:ConditionCheckItem'], keys: ['ADDR#*', 'DOM#*', 'SUB#*'] },
    ]);
  });

  it("creates only identities tagged as the project's, and changes or deletes no other identity", () => {
    const ses = statementsOf(synth(), 'AdminDomainsFunction').filter(
      (s) => s.Effect === 'Allow' && actionsOf(s).some((a) => a.startsWith('ses:')),
    );
    const create = ses.find((s) => actionsOf(s).includes('ses:CreateEmailIdentity'));
    const manage = ses.find((s) => actionsOf(s).includes('ses:GetEmailIdentity'));

    expect(ses).toHaveLength(2);
    expect(create).toBeDefined();
    expect(manage).toBeDefined();
    for (const s of ses) {
      // This account and region only: arn:<partition>:ses:ap-southeast-1:123456789012:identity/*
      expect(s.Resource).toEqual({
        'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':ses:ap-southeast-1:123456789012:identity/*']],
      });
    }
    expect(actionsOf(create!).sort()).toEqual(['ses:CreateEmailIdentity', 'ses:TagResource']);
    expect(create?.Condition).toEqual({
      StringEquals: { 'aws:RequestTag/managed-by': 'aws-serverless-mail' },
      'ForAllValues:StringEquals': { 'aws:TagKeys': ['managed-by'] },
    });
    expect(actionsOf(manage!).sort()).toEqual([
      'ses:DeleteEmailIdentity',
      'ses:GetEmailIdentity',
      'ses:PutEmailIdentityFeedbackAttributes',
      'ses:PutEmailIdentityMailFromAttributes',
    ]);
    expect(manage?.Condition).toEqual({
      StringEquals: { 'aws:ResourceTag/managed-by': 'aws-serverless-mail' },
    });
  });

  it("can never tag or delete the platform's own identity, which invitations go out from", () => {
    const denied = (template: Template) => statementsOf(template, 'AdminDomainsFunction').filter((s) => s.Effect === 'Deny');

    expect(denied(synth())).toEqual([
      {
        Effect: 'Deny',
        Action: ['ses:TagResource', 'ses:DeleteEmailIdentity'],
        Resource: {
          'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':ses:ap-southeast-1:123456789012:identity/example.net']],
        },
      },
    ]);
    expect(denied(synth(null))).toEqual([]);
  });

  it('keeps 14 days of logs', () => {
    synth().hasResourceProperties('AWS::Logs::LogGroup', {
      LogGroupName: '/aws/lambda/aws-serverless-mail-admin-domains',
      RetentionInDays: 14,
    });
  });
});

describe('ApiStack send function', () => {
  it('is its own arm64 Go function that knows the outbox, the queue and the daily limits', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-submit',
      Architectures: ['arm64'],
      Environment: {
        Variables: {
          TABLE_NAME: Match.anyValue(),
          USER_POOL_ID: Match.anyValue(),
          CLIENT_ID: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
          OUTBOUND_QUEUE_URL: Match.anyValue(),
          SEND_LIMIT_PER_USER: '200',
          SEND_LIMIT_PER_DOMAIN: '1000',
        },
      },
    });
  });

  it('has the memory and time to build a message with 25 MB of files', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-submit',
      MemorySize: 1024,
      Timeout: 25,
    });
  });

  it('reads the table, puts only the outbox, envelopes and uploads, and queues only to the outbound queue', () => {
    expect(unscopedActions('SubmitFunction')).toEqual([...TABLE_READS, 's3:GetObject', 's3:PutObject', 'sqs:SendMessage']);
    const statements = statementsOf(synth(), 'SubmitFunction');
    const put = statements.find((s) => actionsOf(s).includes('s3:PutObject'));
    const putResources = JSON.stringify(put?.Resource);
    expect(['/outbound/*', '/envelopes/*', '/tmp/uploads/*'].map((p) => putResources.includes(p))).toEqual([true, true, true]);
    expect(putResources).not.toMatch(/inbound|parsed|"\/\*"/);
    // Files to send: the user's uploads, the mail a forward takes attachments
    // from, and a draft's own files (#86).
    const get = statements.find((s) => actionsOf(s).includes('s3:GetObject'));
    const getResources = JSON.stringify(get?.Resource);
    expect(['/tmp/uploads/*', '/inbound/*', '/outbound/*', '/drafts/*'].map((p) => getResources.includes(p))).toEqual([true, true, true, true]);
    expect(getResources).not.toMatch(/parsed|envelopes|dsn|"\/\*"/);
    const queue = statements.find((s) => actionsOf(s).includes('sqs:SendMessage'));
    // The queue comes from the outbound stack, as a cross-stack import of its ARN.
    expect(JSON.stringify(queue?.Resource)).toMatch(/Fn::ImportValue.*Outbound.*Arn/);
  });

  it('counts sends and keeps their idempotency keys, and writes nothing else in the table', () => {
    expectScopedWrites('SubmitFunction', [
      { actions: ['dynamodb:UpdateItem'], keys: ['SNDC#*'] },
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], keys: ['SNDK#*'] },
    ]);
  });

  it('serves only POST /api/send and POST /api/uploads', () => {
    const template = synth();

    const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'))
      .filter((r) => JSON.stringify(r.Properties.Target).includes('SendIntegration'))
      .map((r) => r.Properties.RouteKey as string);
    expect(routes.sort()).toEqual(['POST /api/send', 'POST /api/uploads']);
    const permissions = Object.values(template.findResources('AWS::Lambda::Permission')).filter((p) =>
      JSON.stringify(p.Properties.FunctionName).includes('SubmitFunction'),
    );
    expect(permissions).toHaveLength(2);
  });
});

describe('ApiStack mailbox function', () => {
  it('is its own arm64 Go function that knows the mail bucket, for drafts', () => {
    synth().hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'aws-serverless-mail-mailbox',
      Architectures: ['arm64'],
      // A draft of up to 25 MB of files is read and written whole (#86).
      MemorySize: 1024,
      Timeout: 25,
      Environment: {
        Variables: {
          TABLE_NAME: Match.anyValue(),
          USER_POOL_ID: Match.anyValue(),
          CLIENT_ID: Match.anyValue(),
          BUCKET_NAME: Match.anyValue(),
        },
      },
    });
  });

  it('reads the table, puts and deletes only the objects of drafts, and queues only confirmation codes', () => {
    expect(unscopedActions('MailboxFunction')).toEqual([...TABLE_READS, 's3:DeleteObject', 's3:GetObject', 's3:PutObject', 's3:PutObject', 'sqs:SendMessage'].sort());
    // A draft's files (#86): uploads, the mail it takes attachments from, and its previous draft.
    const get = statementsOf(synth(), 'MailboxFunction').find((s) => s.Action === 's3:GetObject');
    const getResources = JSON.stringify(get?.Resource);
    expect(['/tmp/uploads/*', '/inbound/*', '/outbound/*', '/drafts/*'].map((p) => getResources.includes(p))).toEqual([true, true, true, true]);
    expect(getResources).not.toMatch(/parsed|envelopes|dsn|"\/\*"/);
    const drafts = statementsOf(synth(), 'MailboxFunction').find((s) => actionsOf(s).includes('s3:DeleteObject'));
    expect(actionsOf(drafts!).sort()).toEqual(['s3:DeleteObject', 's3:PutObject']);
    const resources = JSON.stringify(drafts?.Resource);
    expect([resources.includes('/drafts/*'), resources.includes('/parsed/draft-*')]).toEqual([true, true]);
    // Never the parsed form of received or sent mail, nor any other prefix.
    expect(resources).not.toMatch(/parsed\/\*|inbound|outbound|"\/\*"/);
    // Forwarding confirmation codes (#23) go out through the outbox: put only.
    const outbox = statementsOf(synth(), 'MailboxFunction').find((s) => s.Action === 's3:PutObject');
    expect(JSON.stringify(outbox?.Resource)).toMatch(/outbound\/\*.*envelopes\/\*/);
  });

  it('changes only the users\' mailboxes and the shared blobs\' reference counts', () => {
    expectScopedWrites('MailboxFunction', [
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['USR#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['BLOB#*'] },
      // The daily count of forwarding confirmation codes (#23).
      { actions: ['dynamodb:UpdateItem'], keys: ['FWS#*'] },
      // The devices that show new mail (#28).
      { actions: ['dynamodb:UpdateItem'], keys: ['PUSH#*'] },
    ]);
  });

  it('serves only the message changes, the settings it keeps and drafts', () => {
    const template = synth();

    const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'))
      .filter((r) => JSON.stringify(r.Properties.Target).includes('MailboxIntegration'))
      .map((r) => r.Properties.RouteKey as string)
      .sort();
    expect(routes).toEqual([
      'DELETE /api/drafts/{uid}',
      'DELETE /api/messages/{folder}/{uid}',
      'PATCH /api/messages/{folder}/{uid}',
      'POST /api/drafts',
      'POST /api/messages/{folder}/bulk',
      'POST /api/messages/{folder}/{uid}/move',
      'DELETE /api/settings/forwarding',
      'POST /api/settings/forwarding/verify',
      'PUT /api/settings/forwarding',
      'GET /api/settings/notifications',
      'PUT /api/settings/notifications',
      'POST /api/settings/notifications/devices',
      'DELETE /api/settings/notifications/devices/{device}',
      'PUT /api/settings/sender-name',
      'PUT /api/settings/signature',
      'PUT /api/settings/vacation',
    ].sort());
    const permissions = Object.values(template.findResources('AWS::Lambda::Permission')).filter((p) =>
      JSON.stringify(p.Properties.FunctionName).includes('MailboxFunction'),
    );
    expect(permissions).toHaveLength(16);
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

  it('sends only the user write routes to the user-management function', () => {
    const template = synth();

    const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'));
    const toUsers = routes
      .filter((r) => JSON.stringify(r.Properties.Target).includes('UsersIntegration'))
      .map((r) => r.Properties.RouteKey as string)
      .sort();
    expect(toUsers).toEqual([
      'DELETE /api/admin/domains/{domain}/users/{local}',
      'PATCH /api/admin/domains/{domain}/users/{local}',
      'POST /api/admin/domains/{domain}/users',
      'POST /api/admin/domains/{domain}/users/{local}/invite',
      'POST /api/admin/domains/{domain}/users/{local}/password-reset',
      'POST /api/admin/domains/{domain}/users/{local}/totp-reset',
    ]);
    const usersIntegration = Object.entries(template.findResources('AWS::ApiGatewayV2::Integration')).find(([id]) =>
      id.includes('UsersIntegration'),
    );
    expect(JSON.stringify(usersIntegration?.[1].Properties.IntegrationUri)).toContain('AdminUsersFunction');
  });

  it('sends only the domain write routes to the domain-management function', () => {
    const template = synth();

    const toDomains = Object.values(template.findResources('AWS::ApiGatewayV2::Route'))
      .filter((r) => JSON.stringify(r.Properties.Target).includes('DomainsIntegration'))
      .map((r) => r.Properties.RouteKey as string)
      .sort();
    expect(toDomains).toEqual([
      'DELETE /api/admin/domains/{domain}',
      'PATCH /api/admin/domains/{domain}',
      'POST /api/admin/domains',
      'POST /api/admin/domains/{domain}/check',
      'POST /api/admin/domains/{domain}/identity',
    ]);
    const integration = Object.entries(template.findResources('AWS::ApiGatewayV2::Integration')).find(([id]) =>
      id.includes('DomainsIntegration'),
    );
    expect(JSON.stringify(integration?.[1].Properties.IntegrationUri)).toContain('AdminDomainsFunction');
    // Without its invoke permission a route answers 500 at run time, though synth passes.
    const permissions = Object.values(template.findResources('AWS::Lambda::Permission'))
      .filter((p) => JSON.stringify(p.Properties.FunctionName).includes('AdminDomainsFunction'))
      .map((p) => JSON.stringify(p.Properties.SourceArn));
    expect(permissions).toHaveLength(5);
    for (const route of [
      '/api/admin/domains"',
      '/api/admin/domains/{domain}/check"',
      '/api/admin/domains/{domain}/identity"',
      '/api/admin/domains/{domain}"',
    ]) {
      expect(permissions.some((arn) => arn.includes(route))).toBe(true);
    }
  });

  it('has no route without the authorizer but the two for a forgotten password', () => {
    const authorizationOf = (template: Template) =>
      Object.values(template.findResources('AWS::ApiGatewayV2::Route')).map(
        (r) => [r.Properties.RouteKey as string, r.Properties.AuthorizationType as string] as const,
      );

    const routes = authorizationOf(synth());
    expect(routes.length).toBeGreaterThan(0);
    expect(routes.filter(([, type]) => type !== 'JWT').sort()).toEqual([
      ['POST /api/recovery/code', 'NONE'],
      ['POST /api/recovery/password', 'NONE'],
    ]);
    // Without the platform sender there is no recovery, so no public route either.
    expect(authorizationOf(synth(null)).filter(([, type]) => type !== 'JWT')).toEqual([]);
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

describe('domain checker (#16)', () => {
  const fnOf = (template: Template) =>
    Object.values(template.findResources('AWS::Lambda::Function')).find(
      (f) => f.Properties.FunctionName === 'aws-serverless-mail-domain-checker',
    );

  it('runs every five minutes, with the table and the platform sender', () => {
    const template = synth();
    const fn = fnOf(template);

    expect(fn?.Properties.Environment.Variables).toEqual({ TABLE_NAME: expect.anything(), NOTICE_FROM: 'noreply@example.net' });
    template.hasResourceProperties('AWS::Events::Rule', {
      ScheduleExpression: 'rate(5 minutes)',
      State: 'ENABLED',
      Targets: Match.arrayWith([Match.objectLike({ Arn: Match.anyValue() })]),
    });
  });

  it('reads the table and writes only domains and the audit log', () => {
    expect(unscopedActions('DomainCheckerFunction')).toEqual(TABLE_READS);
    expectScopedWrites('DomainCheckerFunction', [
      { actions: ['dynamodb:UpdateItem'], keys: ['DOM#*'] },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'] },
    ]);
  });

  it("reads only the project's identities, and sends only from the platform address", () => {
    const ses = statementsOf(synth(), 'DomainCheckerFunction').filter((s) => actionsOf(s).some((a) => a.startsWith('ses:')));

    expect(ses.map(actionsOf)).toEqual([['ses:GetEmailIdentity'], ['ses:SendEmail']]);
    expect(ses[0]?.Condition).toEqual({ StringEquals: { 'aws:ResourceTag/managed-by': 'aws-serverless-mail' } });
    expect(ses[1]?.Condition).toEqual({ StringEquals: { 'ses:FromAddress': 'noreply@example.net' } });
  });

  it('tells nobody, and may send nothing, without a platform sender', () => {
    const template = synth(null);
    const ses = statementsOf(template, 'DomainCheckerFunction').filter((s) => actionsOf(s).includes('ses:SendEmail'));

    expect(ses).toEqual([]);
    expect(fnOf(template)?.Properties.Environment.Variables.NOTICE_FROM).toBeUndefined();
  });

  it('raises an alarm when a round fails', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      Dimensions: [{ Name: 'FunctionName', Value: Match.anyValue() }],
      AlarmDescription: Match.stringLikeRegexp('domain-checker.* 2 times in 15 minutes'),
      // It runs every 5 minutes, so it could never fail 3 times in 5.
      Period: 900,
      Threshold: 2,
    });
  });
});

describe('trash purger (#114)', () => {
  it('runs once a day with the table and the user pool', () => {
    const template = synth();
    const fn = Object.values(template.findResources('AWS::Lambda::Function')).find(
      (f) => f.Properties.FunctionName === 'aws-serverless-mail-trash-purger',
    );

    expect(fn?.Properties.Environment.Variables).toEqual({ TABLE_NAME: expect.anything(), USER_POOL_ID: expect.anything() });
    template.hasResourceProperties('AWS::Events::Rule', {
      Name: 'aws-serverless-mail-trash-purger',
      ScheduleExpression: 'cron(0 19 * * ? *)',
      State: 'ENABLED',
    });
  });

  it('changes only mailboxes and the reference counts of raw mail, and has no access to S3', () => {
    expect(unscopedActions('TrashPurgerFunction')).toEqual(['cognito-idp:AdminDeleteUser', ...TABLE_READS]);
    expectScopedWrites('TrashPurgerFunction', [
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['USR#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['BLOB#*'] },
      // The rest of a deleted mailbox: its thread index, its devices, its recovery address and its entry in the list (#183).
      { actions: ['dynamodb:DeleteItem'], keys: ['MID#*', 'PUSH#*', 'RCV#*', 'DELETED'] },
    ]);
  });

  it('scans nothing but keys, and deletes sign-ins of this user pool only (#183)', () => {
    const statements = statementsOf(synth(), 'TrashPurgerFunction');
    const scan = statements.filter((s) => actionsOf(s).includes('dynamodb:Scan'));
    const idp = statements.filter((s) => actionsOf(s).some((a) => a.startsWith('cognito-idp:')));

    expect(scan.map(actionsOf)).toEqual([['dynamodb:Scan']]);
    expect(scan[0]?.Condition).toEqual({
      StringEquals: { 'dynamodb:Select': 'SPECIFIC_ATTRIBUTES' },
      'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK'] },
      Null: { 'dynamodb:Attributes': 'false' },
    });
    expect(idp.map(actionsOf)).toEqual([['cognito-idp:AdminDeleteUser']]);
    expect(idp[0]?.Resource).toEqual({ 'Fn::ImportValue': expect.stringMatching(/^Support:ExportsOutputFnGetAttPool[0-9A-F]+Arn/) });
  });

  it('raises an alarm on the first failed run, because the next is a day away', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-trash-purger-errors',
      Threshold: 1,
    });
  });
});

describe('janitor (#114)', () => {
  it('runs once a week, after the trash purger, with the table and the bucket', () => {
    const template = synth();
    const fn = Object.values(template.findResources('AWS::Lambda::Function')).find((f) => f.Properties.FunctionName === 'aws-serverless-mail-janitor');

    expect(fn?.Properties.Environment.Variables).toEqual({ TABLE_NAME: expect.anything(), BUCKET_NAME: expect.anything() });
    template.hasResourceProperties('AWS::Events::Rule', {
      Name: 'aws-serverless-mail-janitor',
      ScheduleExpression: 'cron(0 20 ? * SUN *)',
      State: 'ENABLED',
    });
  });

  it('reads only keys and reference counts, and can delete no item but a count', () => {
    const dynamodb = statementsOf(synth(), 'JanitorFunction').filter((s) => actionsOf(s).some((a) => a.startsWith('dynamodb:')));

    expect(dynamodb.map(actionsOf)).toEqual([['dynamodb:Scan'], ['dynamodb:DeleteItem']]);
    expect(dynamodb[0]?.Condition).toEqual({
      StringEquals: { 'dynamodb:Select': 'SPECIFIC_ATTRIBUTES' },
      'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['PK', 'SK', 'blobKey', 'refs'] },
      Null: { 'dynamodb:Attributes': 'false' },
    });
    expect(dynamodb[1]?.Condition).toEqual({
      'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['BLOB#*'] },
      Null: { 'dynamodb:LeadingKeys': 'false' },
    });
  });

  it('lists and deletes stored mail, but cannot read it or destroy its old versions', () => {
    const s3 = statementsOf(synth(), 'JanitorFunction').filter((s) => actionsOf(s).some((a) => a.startsWith('s3:')));

    expect(s3.map(actionsOf)).toEqual([['s3:ListBucket'], ['s3:DeleteObject']]);
    expect(s3[0]?.Condition).toEqual({ StringEquals: { 's3:prefix': ['inbound/', 'outbound/', 'dsn/', 'drafts/'] } });
    const resources = JSON.stringify(s3[1]?.Resource);
    for (const prefix of ['inbound', 'outbound', 'dsn', 'drafts', 'parsed', 'envelopes']) {
      expect(resources).toContain(`/${prefix}/*"`);
    }
    expect(resources).not.toContain('tmp/');
  });

  it('raises an alarm on the first failed run, because the next is a week away', () => {
    synth().hasResourceProperties('AWS::CloudWatch::Alarm', { AlarmName: 'aws-serverless-mail-janitor-errors', Threshold: 1 });
  });
});

describe('password recovery (#114)', () => {
  it('is its own function, which knows the platform sender and no mail bucket', () => {
    const fn = Object.values(synth().findResources('AWS::Lambda::Function')).find(
      (f) => f.Properties.FunctionName === 'aws-serverless-mail-recovery',
    );
    expect(fn?.Properties.Architectures).toEqual(['arm64']);
    expect(Object.keys(fn?.Properties.Environment.Variables ?? {}).sort()).toEqual(['CLIENT_ID', 'NOTICE_FROM', 'TABLE_NAME', 'USER_POOL_ID']);
    expect(fn?.Properties.Environment.Variables.NOTICE_FROM).toBe('noreply@example.net');
  });

  it('does not exist without a platform sender', () => {
    expect(JSON.stringify(synth(null).toJSON())).not.toMatch(/recovery"|RecoveryFunction/);
  });

  it('reads no mail and no audit log, and writes only recovery items and the audit log', () => {
    expectScopedWrites('RecoveryFunction', [
      { actions: ['dynamodb:GetItem'], keys: ['MBX#*', 'SUB#*', 'DOM#*', 'RCV#*'] },
      { actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'], keys: ['RCV#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['PUSH#*'] },
      { actions: ['dynamodb:UpdateItem'], keys: ['RCVA#*', 'RCVP#*'] },
      { actions: ['dynamodb:PutItem'], keys: ['AUD#*'] },
      { actions: ['dynamodb:ConditionCheckItem'], keys: ['SUB#*'] },
    ]);
  });

  it('sets passwords and ends sessions in the project pool, and cannot touch the authenticator app', () => {
    const statements = statementsOf(synth(), 'RecoveryFunction');
    expect(unscopedActions('RecoveryFunction')).toEqual(['cognito-idp:AdminSetUserPassword', 'cognito-idp:AdminUserGlobalSignOut']);
    const idp = statements.filter((s) => actionsOf(s).some((a) => a.startsWith('cognito-idp:')));
    expect(idp).toHaveLength(1);
    expect(idp[0]?.Resource).toEqual({ 'Fn::ImportValue': expect.stringMatching(/^Support:ExportsOutputFnGetAttPool[0-9A-F]+Arn/) });
    const ses = statements.filter((s) => actionsOf(s).some((a) => a.startsWith('ses:')));
    expect(ses.map(actionsOf)).toEqual([['ses:SendEmail']]);
    expect(ses[0]?.Condition).toEqual({ StringEquals: { 'ses:FromAddress': 'noreply@example.net' } });
  });

  it('serves its settings routes with a sign-in and the two public ones without', () => {
    const template = synth();
    const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'))
      .filter((r) => JSON.stringify(r.Properties.Target).includes('Recovery'))
      .map((r) => r.Properties.RouteKey as string)
      .sort();
    expect(routes).toEqual([
      'DELETE /api/settings/recovery',
      'GET /api/settings/recovery',
      'POST /api/recovery/code',
      'POST /api/recovery/password',
      'POST /api/settings/recovery/verify',
      'PUT /api/settings/recovery',
    ]);
    const permissions = Object.values(template.findResources('AWS::Lambda::Permission')).filter((p) =>
      JSON.stringify(p.Properties.FunctionName).includes('RecoveryFunction'),
    );
    expect(permissions).toHaveLength(6);
  });

  it('throttles the public routes on their own, once they exist', () => {
    const template = synth();
    const stage = Object.values(template.findResources('AWS::ApiGatewayV2::Stage'))[0];
    const limit = { ThrottlingRateLimit: 1, ThrottlingBurstLimit: 5 };
    expect(stage?.Properties.RouteSettings).toEqual({ 'POST /api/recovery/code': limit, 'POST /api/recovery/password': limit });
    // CloudFormation refuses settings for a route that is not there yet.
    const routes = Object.entries(template.findResources('AWS::ApiGatewayV2::Route'))
      .filter(([, r]) => r.Properties.AuthorizationType === 'NONE')
      .map(([id]) => id);
    expect(stage?.DependsOn).toEqual(expect.arrayContaining(routes));
    expect(Object.values(synth(null).findResources('AWS::ApiGatewayV2::Stage'))[0]?.Properties.RouteSettings).toBeUndefined();
  });

  it('alarms when it crashes, and on the first failure nobody is told about', () => {
    const template = synth();
    template.hasResourceProperties('AWS::CloudWatch::Alarm', { AlarmName: 'aws-serverless-mail-recovery-errors', Threshold: 3 });
    template.hasResourceProperties('AWS::Logs::MetricFilter', { FilterPattern: '{ $.level = "ERROR" }' });
    template.hasResourceProperties('AWS::CloudWatch::Alarm', {
      AlarmName: 'aws-serverless-mail-recovery-failures',
      MetricName: 'RecoveryFailures',
      Threshold: 1,
      AlarmActions: Match.anyValue(),
    });
  });
});
