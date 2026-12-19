import { CliCredentialsStackSynthesizer, Duration, RemovalPolicy, Stack, type StackProps } from 'aws-cdk-lib';
import * as cloudtrail from 'aws-cdk-lib/aws-cloudtrail';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3 from 'aws-cdk-lib/aws-s3';
import type { Construct } from 'constructs';
import { AUDIT_TRAIL_NAME, auditBucketName } from './names';

/** How long the trail's log files are kept. */
const LOG_RETENTION = Duration.days(365);
/** How long an overwritten or deleted log file stays recoverable. */
const OLD_VERSION_RETENTION = Duration.days(30);

/**
 * The account's record of management events (#114, T5): every API call that
 * changes or reads the account's resources, in every region, from root, the
 * CDK roles and the app's own roles alike. The account is shared with other
 * workloads (ADR-012), so the trail covers them too.
 *
 * Management events to S3 are free for one trail; only the bucket's storage
 * is paid. Like MailCdkGuard, this stack is deployed only with direct admin
 * credentials, and the CDK boundary denies every role under it any change to
 * the trail or its bucket, so the roles it records cannot hide what they did.
 */
export class AuditStack extends Stack {
  constructor(scope: Construct, id: string, props: StackProps) {
    super(scope, id, { ...props, synthesizer: new CliCredentialsStackSynthesizer(), terminationProtection: true });

    const bucket = new s3.Bucket(this, 'TrailBucket', {
      bucketName: auditBucketName(this.account, this.region),
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      objectOwnership: s3.ObjectOwnership.BUCKET_OWNER_ENFORCED,
      enforceSSL: true,
      versioned: true,
      removalPolicy: RemovalPolicy.RETAIN,
      lifecycleRules: [{ expiration: LOG_RETENTION, noncurrentVersionExpiration: OLD_VERSION_RETENTION }],
    });

    // CloudTrail writes here only for this trail, not for another account's
    // or another trail that names this bucket (confused deputy).
    const trailArn = this.formatArn({ service: 'cloudtrail', resource: 'trail', resourceName: AUDIT_TRAIL_NAME });
    bucket.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'OnlyThisTrail',
        effect: iam.Effect.DENY,
        principals: [new iam.ServicePrincipal('cloudtrail.amazonaws.com')],
        actions: ['s3:GetBucketAcl', 's3:PutObject'],
        resources: [bucket.bucketArn, bucket.arnForObjects('*')],
        conditions: { StringNotEquals: { 'aws:SourceArn': trailArn } },
      }),
    );

    new cloudtrail.Trail(this, 'Trail', {
      trailName: AUDIT_TRAIL_NAME,
      bucket,
      isMultiRegionTrail: true,
      includeGlobalServiceEvents: true,
      enableFileValidation: true,
      managementEvents: cloudtrail.ReadWriteType.ALL,
      sendToCloudWatchLogs: false,
    });
  }
}
