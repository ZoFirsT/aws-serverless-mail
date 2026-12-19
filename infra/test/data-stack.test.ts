import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { describe, expect, it } from 'vitest';
import { DataStack } from '../lib/data-stack';

const ENV = { account: '123456789012', region: 'ap-southeast-1' };

function synth(uploadOrigins?: readonly string[]): Template {
  const app = new App();
  return Template.fromStack(new DataStack(app, 'TestData', { env: ENV, uploadOrigins }));
}

describe('DataStack table', () => {
  it('is an on-demand single table keyed by PK and SK', () => {
    synth().hasResourceProperties('AWS::DynamoDB::Table', {
      TableName: 'aws-serverless-mail-data',
      BillingMode: 'PAY_PER_REQUEST',
      KeySchema: [
        { AttributeName: 'PK', KeyType: 'HASH' },
        { AttributeName: 'SK', KeyType: 'RANGE' },
      ],
    });
  });

  it('has point-in-time recovery, TTL on expiresAt and a stream with old images', () => {
    synth().hasResourceProperties('AWS::DynamoDB::Table', {
      PointInTimeRecoverySpecification: { PointInTimeRecoveryEnabled: true },
      TimeToLiveSpecification: { AttributeName: 'expiresAt', Enabled: true },
      StreamSpecification: { StreamViewType: 'NEW_AND_OLD_IMAGES' },
    });
  });

  it('has the thread (GSI1) and delta-sync (GSI2) indexes', () => {
    synth().hasResourceProperties('AWS::DynamoDB::Table', {
      GlobalSecondaryIndexes: Match.arrayWith([
        Match.objectLike({
          IndexName: 'GSI1',
          KeySchema: [
            { AttributeName: 'GSI1PK', KeyType: 'HASH' },
            { AttributeName: 'GSI1SK', KeyType: 'RANGE' },
          ],
        }),
        Match.objectLike({
          IndexName: 'GSI2',
          KeySchema: [
            { AttributeName: 'GSI2PK', KeyType: 'HASH' },
            { AttributeName: 'GSI2SK', KeyType: 'RANGE' },
          ],
        }),
      ]),
    });
  });

  it('is retained and protected from deletion', () => {
    synth().hasResource('AWS::DynamoDB::Table', {
      DeletionPolicy: 'Retain',
      UpdateReplacePolicy: 'Retain',
      Properties: Match.objectLike({ DeletionProtectionEnabled: true }),
    });
  });
});

describe('DataStack mail store bucket', () => {
  it('is named after the project, account and region', () => {
    synth().hasResourceProperties('AWS::S3::Bucket', {
      BucketName: 'aws-serverless-mail-store-123456789012-ap-southeast-1',
    });
  });

  it('blocks public access, encrypts with SSE-S3 and keeps versions', () => {
    synth().hasResourceProperties('AWS::S3::Bucket', {
      PublicAccessBlockConfiguration: {
        BlockPublicAcls: true,
        BlockPublicPolicy: true,
        IgnorePublicAcls: true,
        RestrictPublicBuckets: true,
      },
      BucketEncryption: {
        ServerSideEncryptionConfiguration: [{ ServerSideEncryptionByDefault: { SSEAlgorithm: 'AES256' } }],
      },
      VersioningConfiguration: { Status: 'Enabled' },
    });
  });

  it('expires temporary files, old versions and abandoned uploads, and archives large old mail', () => {
    synth().hasResourceProperties('AWS::S3::Bucket', {
      LifecycleConfiguration: {
        Rules: Match.arrayWith([
          Match.objectLike({ Prefix: 'tmp/', ExpirationInDays: 1, Status: 'Enabled' }),
          Match.objectLike({ NoncurrentVersionExpiration: { NoncurrentDays: 30 }, ExpiredObjectDeleteMarker: true, Status: 'Enabled' }),
          Match.objectLike({ AbortIncompleteMultipartUpload: { DaysAfterInitiation: 1 }, Status: 'Enabled' }),
          Match.objectLike({
            Prefix: 'inbound/',
            TagFilters: [{ Key: 'unrouted', Value: 'true' }],
            ExpirationInDays: 30,
            Status: 'Enabled',
          }),
          Match.objectLike({
            ObjectSizeGreaterThan: 131072,
            Transitions: [{ StorageClass: 'GLACIER_IR', TransitionInDays: 180 }],
            Status: 'Enabled',
          }),
        ]),
      },
    });
  });

  it('is retained when the stack is deleted', () => {
    synth().hasResource('AWS::S3::Bucket', { DeletionPolicy: 'Retain', UpdateReplacePolicy: 'Retain' });
  });

  it('denies requests without TLS', () => {
    synth().hasResourceProperties('AWS::S3::BucketPolicy', {
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({
            Effect: 'Deny',
            Action: 's3:*',
            Condition: { Bool: { 'aws:SecureTransport': 'false' } },
          }),
        ]),
      },
    });
  });

  it('lets only this account’s receipt rule set write inbound mail', () => {
    const policies = synth().findResources('AWS::S3::BucketPolicy');
    const statements = Object.values(policies).flatMap(
      (policy) => policy.Properties.PolicyDocument.Statement as Record<string, unknown>[],
    );

    const ses = statements.find((s) => s.Sid === 'AllowSesInbound');

    expect(ses).toMatchObject({
      Effect: 'Allow',
      Principal: { Service: 'ses.amazonaws.com' },
      Action: 's3:PutObject',
      Condition: { StringEquals: { 'aws:SourceAccount': '123456789012' } },
    });
    expect(JSON.stringify(ses?.Resource)).toContain('/inbound/*');
    expect(JSON.stringify(ses?.Condition)).toContain(':receipt-rule-set/aws-serverless-mail-inbound:receipt-rule/*');
  });
});

describe('DataStack uploads', () => {
  it('lets the webmail origin, and no other, PUT files straight into the bucket', () => {
    synth(['https://webmail.example.net']).hasResourceProperties('AWS::S3::Bucket', {
      CorsConfiguration: {
        CorsRules: [
          {
            AllowedMethods: ['PUT'],
            AllowedOrigins: ['https://webmail.example.net'],
            AllowedHeaders: ['content-type'],
            MaxAge: 3600,
          },
        ],
      },
    });
  });

  it('allows no cross-origin requests without a webmail origin', () => {
    synth().hasResourceProperties('AWS::S3::Bucket', { CorsConfiguration: Match.absent() });
  });

  it('deletes uploads, old versions included, after a day', () => {
    const rules = Object.values(synth().findResources('AWS::S3::Bucket'))[0]?.Properties.LifecycleConfiguration.Rules as {
      Id: string;
      Prefix?: string;
      ExpirationInDays?: number;
      NoncurrentVersionExpiration?: { NoncurrentDays: number };
    }[];
    expect(rules.find((r) => r.Id === 'expire-tmp')).toMatchObject({
      Prefix: 'tmp/',
      ExpirationInDays: 1,
      NoncurrentVersionExpiration: { NoncurrentDays: 1 },
    });
  });

  it('expires forwarded copies and codes a month after they were queued, and no other sent mail', () => {
    const rules = Object.values(synth().findResources('AWS::S3::Bucket'))[0]?.Properties.LifecycleConfiguration.Rules as {
      Prefix?: string;
      ExpirationInDays?: number;
      NoncurrentVersionExpiration?: { NoncurrentDays: number };
    }[];
    const sent = rules.filter((r) => /^(outbound|envelopes|parsed)\//.test(r.Prefix ?? ''));
    expect(sent.map((r) => r.Prefix).sort()).toEqual(['envelopes/TMP', 'outbound/TMP', 'parsed/TMP']);
    for (const rule of sent) {
      // Longer than a job can wait: 14 days in a queue, and 14 more if it is redriven.
      expect(rule).toMatchObject({ ExpirationInDays: 30, NoncurrentVersionExpiration: { NoncurrentDays: 1 } });
    }
  });
});
