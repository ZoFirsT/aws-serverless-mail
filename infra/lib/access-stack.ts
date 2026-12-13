import { ArnFormat, Stack, type StackProps } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as identitystore from 'aws-cdk-lib/aws-identitystore';
import * as sso from 'aws-cdk-lib/aws-sso';
import type { Construct } from 'constructs';
import { isIdentityCenterInstanceArn, isIdentityStoreId, PROJECT_NAME } from './config';

/** Default qualifier created by `cdk bootstrap`. */
const CDK_QUALIFIER = 'hnb659fds';
const OPERATOR_SESSION = 'PT8H';
const ADMIN_SESSION = 'PT1H';
/** Project resources must be named with this prefix for the operator to change them (ADR-014). */
const RESOURCE_PREFIX = `${PROJECT_NAME}-*`;

export interface AccessStackProps extends StackProps {
  /** ARN of the organization instance of IAM Identity Center. */
  readonly instanceArn: string;
  /** ID of the Identity Center directory, e.g. d-1234567890. */
  readonly identityStoreId: string;
}

/**
 * Human access to this account through IAM Identity Center (ADR-014).
 * - operator: daily work. Deploys only through the CDK bootstrap roles, reads
 *   the account, and changes data only in resources named after the project.
 * - admin: break-glass AdministratorAccess with a short session.
 * Both are assigned to a group; people are added to it outside the code.
 */
export class AccessStack extends Stack {
  constructor(scope: Construct, id: string, props: AccessStackProps) {
    super(scope, id, props);
    if (!isIdentityCenterInstanceArn(props.instanceArn)) {
      throw new Error(`AccessStack: instanceArn is not an Identity Center instance ARN: ${props.instanceArn}`);
    }
    if (!isIdentityStoreId(props.identityStoreId)) {
      throw new Error(`AccessStack: identityStoreId is not an Identity Center directory ID: ${props.identityStoreId}`);
    }

    const owners = new identitystore.CfnGroup(this, 'OwnersGroup', {
      identityStoreId: props.identityStoreId,
      displayName: `${PROJECT_NAME}-owners`,
      description: `People who run ${PROJECT_NAME}`,
    });

    const operator = new sso.CfnPermissionSet(this, 'OperatorPermissionSet', {
      instanceArn: props.instanceArn,
      name: `${PROJECT_NAME}-operator`,
      description: 'Daily work: deploy through CDK, read the account, operate project resources',
      sessionDuration: OPERATOR_SESSION,
      managedPolicies: ['arn:aws:iam::aws:policy/ReadOnlyAccess'],
      inlinePolicy: new iam.PolicyDocument({ statements: this.operatorStatements() }).toJSON(),
    });

    const admin = new sso.CfnPermissionSet(this, 'AdminPermissionSet', {
      instanceArn: props.instanceArn,
      name: `${PROJECT_NAME}-admin`,
      description: 'Break-glass: cdk bootstrap, IAM fixes and anything the operator cannot do',
      sessionDuration: ADMIN_SESSION,
      managedPolicies: ['arn:aws:iam::aws:policy/AdministratorAccess'],
    });

    for (const [assignmentId, permissionSet] of [
      ['OperatorAssignment', operator],
      ['AdminAssignment', admin],
    ] as const) {
      new sso.CfnAssignment(this, assignmentId, {
        instanceArn: props.instanceArn,
        permissionSetArn: permissionSet.attrPermissionSetArn,
        principalType: 'GROUP',
        principalId: owners.attrGroupId,
        targetType: 'AWS_ACCOUNT',
        targetId: this.account,
      });
    }
  }

  private operatorStatements(): iam.PolicyStatement[] {
    return [
      new iam.PolicyStatement({
        sid: 'DeployThroughCdk',
        actions: ['sts:AssumeRole'],
        resources: [
          this.formatArn({
            service: 'iam',
            region: '',
            resource: 'role',
            resourceName: `cdk-${CDK_QUALIFIER}-*-role-${this.account}-${this.region}`,
          }),
        ],
      }),
      new iam.PolicyStatement({
        sid: 'OperateProjectResources',
        actions: [
          'lambda:InvokeFunction',
          'sqs:SendMessage',
          'sqs:ReceiveMessage',
          'sqs:DeleteMessage',
          'sqs:ChangeMessageVisibility',
          'sqs:PurgeQueue',
          'sqs:StartMessageMoveTask',
          'sqs:CancelMessageMoveTask',
          'sqs:ListMessageMoveTasks',
          'dynamodb:PutItem',
          'dynamodb:UpdateItem',
          'dynamodb:DeleteItem',
          'dynamodb:BatchWriteItem',
          's3:PutObject',
          's3:DeleteObject',
          's3:RestoreObject',
          'states:StartExecution',
          'states:StopExecution',
          'states:RedriveExecution',
        ],
        resources: this.projectResourceArns(),
      }),
      new iam.PolicyStatement({
        sid: 'ManageProjectUsers',
        actions: [
          'cognito-idp:AdminCreateUser',
          'cognito-idp:AdminDisableUser',
          'cognito-idp:AdminEnableUser',
          'cognito-idp:AdminDeleteUser',
          'cognito-idp:AdminResetUserPassword',
          'cognito-idp:AdminAddUserToGroup',
          'cognito-idp:AdminRemoveUserFromGroup',
          'cognito-idp:AdminUserGlobalSignOut',
        ],
        resources: [this.formatArn({ service: 'cognito-idp', resource: 'userpool', resourceName: '*' })],
        conditions: { StringEquals: { 'aws:ResourceTag/Project': PROJECT_NAME } },
      }),
      new iam.PolicyStatement({
        sid: 'SendTestMail',
        actions: ['ses:SendEmail', 'ses:SendRawEmail'],
        resources: [
          this.formatArn({ service: 'ses', resource: 'identity', resourceName: '*' }),
          this.formatArn({ service: 'ses', resource: 'configuration-set', resourceName: RESOURCE_PREFIX }),
        ],
      }),
      new iam.PolicyStatement({
        sid: 'ManageSuppressionAndQuotas',
        actions: [
          'ses:PutSuppressedDestination',
          'ses:DeleteSuppressedDestination',
          'servicequotas:RequestServiceQuotaIncrease',
        ],
        resources: ['*'],
      }),
    ];
  }

  private projectResourceArns(): string[] {
    const colon = ArnFormat.COLON_RESOURCE_NAME;
    return [
      this.formatArn({ service: 'lambda', resource: 'function', resourceName: RESOURCE_PREFIX, arnFormat: colon }),
      this.formatArn({ service: 'sqs', resource: RESOURCE_PREFIX }),
      this.formatArn({ service: 'dynamodb', resource: 'table', resourceName: RESOURCE_PREFIX }),
      this.formatArn({ service: 'dynamodb', resource: 'table', resourceName: `${RESOURCE_PREFIX}/index/*` }),
      this.formatArn({ service: 's3', region: '', account: '', resource: RESOURCE_PREFIX, resourceName: '*' }),
      this.formatArn({ service: 'states', resource: 'stateMachine', resourceName: RESOURCE_PREFIX, arnFormat: colon }),
      this.formatArn({ service: 'states', resource: 'execution', resourceName: `${RESOURCE_PREFIX}:*`, arnFormat: colon }),
    ];
  }
}
