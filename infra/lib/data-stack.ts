import { Duration, RemovalPolicy, Stack, type StackProps } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3 from 'aws-cdk-lib/aws-s3';
import type { Construct } from 'constructs';
import {
  ENVELOPE_PREFIX,
  mailStoreBucketName,
  OUTBOUND_PREFIX,
  PARSED_PREFIX,
  RAW_MAIL_PREFIX,
  RECEIPT_RULE_SET_NAME,
  SHORT_LIVED_ID_PREFIX,
  TABLE_NAME,
  UNROUTED_TAG,
} from './names';

/** Glacier IR bills at least 128 KB per object, so smaller objects stay in Standard. */
const ARCHIVE_MIN_OBJECT_BYTES = 128 * 1024;
const ARCHIVE_AFTER = Duration.days(180);
const TMP_RETENTION = Duration.days(1);
const NONCURRENT_RETENTION = Duration.days(30);
/** Raw mail that reached no mailbox here (another workload's domain, unknown recipients). */
const UNROUTED_RETENTION = Duration.days(30);
/** Sent mail nobody keeps a copy of; longer than its job can wait in the queue, be dead-lettered and redriven. */
const SHORT_LIVED_RETENTION = Duration.days(30);

export interface DataStackProps extends StackProps {
  /** Web origins that may PUT uploads straight into the bucket (#18); none: no CORS. */
  readonly uploadOrigins?: readonly string[];
}

/** How long a browser keeps the bucket's CORS answer. */
const CORS_MAX_AGE_SECONDS = 3600;

/**
 * Mailbox data (architecture section 8): the DynamoDB single table and the S3
 * mail store whose raw messages are the source of truth (ADR-004, ADR-005).
 * Both are retained if the stack is deleted.
 */
export class DataStack extends Stack {
  public readonly table: dynamodb.Table;
  public readonly bucket: s3.Bucket;

  constructor(scope: Construct, id: string, props?: DataStackProps) {
    super(scope, id, props);
    this.table = this.createTable();
    this.bucket = this.createBucket(props?.uploadOrigins ?? []);
  }

  private createTable(): dynamodb.Table {
    const table = new dynamodb.Table(this, 'Table', {
      tableName: TABLE_NAME,
      partitionKey: { name: 'PK', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'SK', type: dynamodb.AttributeType.STRING },
      billingMode: dynamodb.BillingMode.PAY_PER_REQUEST,
      pointInTimeRecoverySpecification: { pointInTimeRecoveryEnabled: true },
      timeToLiveAttribute: 'expiresAt',
      // The janitor reads the old image of TTL-deleted messages to release blobs.
      stream: dynamodb.StreamViewType.NEW_AND_OLD_IMAGES,
      deletionProtection: true,
      removalPolicy: RemovalPolicy.RETAIN,
    });
    for (const index of ['GSI1', 'GSI2']) {
      table.addGlobalSecondaryIndex({
        indexName: index,
        partitionKey: { name: `${index}PK`, type: dynamodb.AttributeType.STRING },
        sortKey: { name: `${index}SK`, type: dynamodb.AttributeType.STRING },
      });
    }
    return table;
  }

  private createBucket(uploadOrigins: readonly string[]): s3.Bucket {
    const bucket = new s3.Bucket(this, 'MailStore', {
      // Only the signed PUT of an upload; every other request stays same-origin or server-side.
      cors:
        uploadOrigins.length > 0
          ? [
              {
                allowedMethods: [s3.HttpMethods.PUT],
                allowedOrigins: [...uploadOrigins],
                allowedHeaders: ['content-type'],
                maxAge: CORS_MAX_AGE_SECONDS,
              },
            ]
          : undefined,
      bucketName: mailStoreBucketName(this.account, this.region),
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      enforceSSL: true,
      versioned: true,
      removalPolicy: RemovalPolicy.RETAIN,
      lifecycleRules: [
        // Uploads to send and other scratch files go for good: the old versions too (#18).
        { id: 'expire-tmp', prefix: 'tmp/', expiration: TMP_RETENTION, noncurrentVersionExpiration: TMP_RETENTION },
        // Forwarded copies and confirmation codes: once sent, nothing reads them again (#114).
        ...[OUTBOUND_PREFIX, ENVELOPE_PREFIX, PARSED_PREFIX].map((prefix) => ({
          id: `expire-short-lived-${prefix.slice(0, -1)}`,
          prefix: `${prefix}${SHORT_LIVED_ID_PREFIX}`,
          expiration: SHORT_LIVED_RETENTION,
          noncurrentVersionExpiration: TMP_RETENTION,
        })),
        // Deleted mail can be restored for this long; then the marker of its deletion goes too.
        { id: 'expire-noncurrent', noncurrentVersionExpiration: NONCURRENT_RETENTION, expiredObjectDeleteMarker: true },
        { id: 'abort-uploads', abortIncompleteMultipartUploadAfter: TMP_RETENTION },
        {
          id: 'expire-unrouted',
          prefix: RAW_MAIL_PREFIX,
          tagFilters: { [UNROUTED_TAG.key]: UNROUTED_TAG.value },
          expiration: UNROUTED_RETENTION,
        },
        {
          id: 'archive-large-old-mail',
          objectSizeGreaterThan: ARCHIVE_MIN_OBJECT_BYTES,
          transitions: [{ storageClass: s3.StorageClass.GLACIER_INSTANT_RETRIEVAL, transitionAfter: ARCHIVE_AFTER }],
        },
      ],
    });
    bucket.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'AllowSesInbound',
        principals: [new iam.ServicePrincipal('ses.amazonaws.com')],
        actions: ['s3:PutObject'],
        resources: [bucket.arnForObjects(`${RAW_MAIL_PREFIX}*`)],
        conditions: {
          StringEquals: { 'aws:SourceAccount': this.account },
          ArnLike: {
            'aws:SourceArn': this.formatArn({
              service: 'ses',
              resource: 'receipt-rule-set',
              resourceName: `${RECEIPT_RULE_SET_NAME}:receipt-rule/*`,
            }),
          },
        },
      }),
    );
    return bucket;
  }
}
