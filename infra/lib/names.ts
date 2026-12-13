import { PROJECT_NAME } from './config';

/**
 * Physical names of operable resources. Each starts with the project name so
 * the operator permission set can reach it (ADR-014); a test enforces this (#36).
 */
export const TABLE_NAME = `${PROJECT_NAME}-data`;
export const RECEIPT_RULE_SET_NAME = `${PROJECT_NAME}-inbound`;

/** S3 names are global, so the bucket name carries the account and region. */
export function mailStoreBucketName(account: string, region: string): string {
  return `${PROJECT_NAME}-store-${account}-${region}`;
}
