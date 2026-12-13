import type { Stack } from 'aws-cdk-lib';

/** Default qualifier created by `cdk bootstrap`. */
export const CDK_QUALIFIER = 'hnb659fds';

/** Bootstrap roles a caller may assume. Never the CloudFormation execution role. */
export type CdkBootstrapRole = 'deploy' | 'file-publishing' | 'image-publishing' | 'lookup';

/**
 * ARN of one CDK bootstrap role, e.g. cdk-hnb659fds-deploy-role-<account>-<region>.
 * Name each role instead of using `cdk-hnb659fds-*`: a wildcard also matches any
 * role a CloudFormation deploy creates with that prefix, which could carry admin rights.
 */
export function cdkBootstrapRoleArn(stack: Stack, kind: CdkBootstrapRole): string {
  return stack.formatArn({
    service: 'iam',
    region: '',
    resource: 'role',
    resourceName: `cdk-${CDK_QUALIFIER}-${kind}-role-${stack.account}-${stack.region}`,
  });
}
