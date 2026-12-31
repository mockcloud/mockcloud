// tests/iac-readback.test.js
// Terraform and Crossplane read back every setting of a resource after each
// change and compare it with what they asked for. These are the reads (and the
// writes that belong to them) their AWS provider needs for an S3 bucket, an
// SQS queue and an IAM user, checked against what AWS answers.
import { describe, it, beforeAll, afterAll, beforeEach } from 'vitest';
import assert from 'node:assert/strict';
import * as S3 from '@aws-sdk/client-s3';
import * as SQS from '@aws-sdk/client-sqs';
import * as IAM from '@aws-sdk/client-iam';
import { startServer } from './helpers/server.js';
import { makeClients } from './helpers/aws.js';

let server, s3, sqs, iam;

beforeAll(async () => {
  server = await startServer();
  ({ s3, sqs, iam } = makeClients(server.endpoint));
});
afterAll(() => server.close());
beforeEach(() => server.resetStore());

const failsWith = (promise, name) => assert.rejects(() => promise, (e) => {
  assert.equal(e.name, name);
  return true;
});

describe('S3 bucket read-back', () => {
  const Bucket = 'readback';
  beforeEach(() => s3.send(new S3.CreateBucketCommand({ Bucket })));

  it('answers 404 with its own code for what is not configured', async () => {
    await failsWith(s3.send(new S3.GetBucketLifecycleConfigurationCommand({ Bucket })), 'NoSuchLifecycleConfiguration');
    await failsWith(s3.send(new S3.GetBucketReplicationCommand({ Bucket })), 'ReplicationConfigurationNotFoundError');
    await failsWith(s3.send(new S3.GetObjectLockConfigurationCommand({ Bucket })), 'ObjectLockConfigurationNotFoundError');
    await failsWith(s3.send(new S3.GetBucketTaggingCommand({ Bucket })), 'NoSuchTagSet');
  });

  it('answers with the defaults of a new bucket', async () => {
    const enc = await s3.send(new S3.GetBucketEncryptionCommand({ Bucket }));
    assert.equal(enc.ServerSideEncryptionConfiguration.Rules[0].ApplyServerSideEncryptionByDefault.SSEAlgorithm, 'AES256');
    assert.equal((await s3.send(new S3.GetBucketLoggingCommand({ Bucket }))).LoggingEnabled, undefined);
    assert.equal((await s3.send(new S3.GetBucketAccelerateConfigurationCommand({ Bucket }))).Status, undefined);
    assert.equal((await s3.send(new S3.GetBucketRequestPaymentCommand({ Bucket }))).Payer, 'BucketOwner');
    assert.equal((await s3.send(new S3.GetBucketLocationCommand({ Bucket }))).LocationConstraint, undefined);
    assert.equal((await s3.send(new S3.GetBucketVersioningCommand({ Bucket }))).Status, undefined);
    const own = await s3.send(new S3.GetBucketOwnershipControlsCommand({ Bucket }));
    assert.equal(own.OwnershipControls.Rules[0].ObjectOwnership, 'BucketOwnerEnforced');
  });

  it('returns what was put, and the default again after a delete', async () => {
    await s3.send(new S3.PutBucketLifecycleConfigurationCommand({
      Bucket, LifecycleConfiguration: { Rules: [{ ID: 'old', Status: 'Enabled', Filter: { Prefix: '' }, Expiration: { Days: 7 } }] },
    }));
    assert.equal((await s3.send(new S3.GetBucketLifecycleConfigurationCommand({ Bucket }))).Rules[0].Expiration.Days, 7);
    await s3.send(new S3.DeleteBucketLifecycleCommand({ Bucket }));
    await failsWith(s3.send(new S3.GetBucketLifecycleConfigurationCommand({ Bucket })), 'NoSuchLifecycleConfiguration');
  });

  it('keeps tags with special characters and reports the region it was created in', async () => {
    const TagSet = [{ Key: 'a&b', Value: '<x>' }, { Key: 'owner', Value: 'dev:alice' }];
    await s3.send(new S3.PutBucketTaggingCommand({ Bucket, Tagging: { TagSet } }));
    assert.deepEqual((await s3.send(new S3.GetBucketTaggingCommand({ Bucket }))).TagSet, TagSet);
    await s3.send(new S3.CreateBucketCommand({ Bucket: 'in-europe', CreateBucketConfiguration: { LocationConstraint: 'eu-west-1' } }));
    assert.equal((await s3.send(new S3.GetBucketLocationCommand({ Bucket: 'in-europe' }))).LocationConstraint, 'eu-west-1');
  });

  it('says NoSuchBucket for a bucket that does not exist', async () => {
    await failsWith(s3.send(new S3.GetBucketEncryptionCommand({ Bucket: 'nope' })), 'NoSuchBucket');
  });

  it('can be emptied by version, the way force-delete does it', async () => {
    for (const Key of ['one', 'two']) await s3.send(new S3.PutObjectCommand({ Bucket, Key, Body: 'x' }));
    const { Versions } = await s3.send(new S3.ListObjectVersionsCommand({ Bucket }));
    assert.deepEqual(Versions.map((v) => v.VersionId), ['null', 'null']);
    await s3.send(new S3.DeleteObjectsCommand({ Bucket, Delete: { Objects: [{ Key: 'one', VersionId: 'null' }] } }));
    await s3.send(new S3.DeleteObjectCommand({ Bucket, Key: 'two', VersionId: 'null' }));
    await s3.send(new S3.DeleteBucketCommand({ Bucket }));
  });
});

describe('SQS queue read-back', () => {
  it('stores tags given at creation and later', async () => {
    const { QueueUrl } = await sqs.send(new SQS.CreateQueueCommand({ QueueName: 'tagged', tags: { env: 'pr-1' } }));
    await sqs.send(new SQS.TagQueueCommand({ QueueUrl, Tags: { owner: 'alice', gone: 'x' } }));
    await sqs.send(new SQS.UntagQueueCommand({ QueueUrl, TagKeys: ['gone'] }));
    assert.deepEqual((await sqs.send(new SQS.ListQueueTagsCommand({ QueueUrl }))).Tags, { env: 'pr-1', owner: 'alice' });
    await assert.rejects(() => sqs.send(new SQS.ListQueueTagsCommand({ QueueUrl: QueueUrl + '-nope' })));
  });

  it('a missing queue is named the way infrastructure tools look for it', async () => {
    const res = await fetch(server.endpoint, {
      method: 'POST',
      headers: { 'content-type': 'application/x-amz-json-1.0', 'x-amz-target': 'AmazonSQS.GetQueueAttributes' },
      body: JSON.stringify({ QueueUrl: `${server.endpoint}/000000000000/nope` }),
    });
    assert.equal(res.status, 400);
    assert.equal(res.headers.get('x-amzn-query-error'), 'AWS.SimpleQueueService.NonExistentQueue;Sender');
  });

  it('does the same over the query protocol', async () => {
    const { QueueUrl } = await sqs.send(new SQS.CreateQueueCommand({ QueueName: 'query' }));
    const call = async (params) => (await fetch(server.endpoint, {
      method: 'POST', body: new URLSearchParams({ ...params, QueueUrl }),
    })).text();
    await call({ Action: 'TagQueue', 'Tag.1.Key': 'a', 'Tag.1.Value': '1', 'Tag.2.Key': 'b', 'Tag.2.Value': '2' });
    await call({ Action: 'UntagQueue', 'TagKey.1': 'a' });
    const xml = await call({ Action: 'ListQueueTags' });
    assert.ok(xml.includes('<Tag><Key>b</Key><Value>2</Value></Tag>') && !xml.includes('<Key>a</Key>'), xml);
  });

  it('reports the AWS defaults and removes an attribute set to nothing', async () => {
    const { QueueUrl } = await sqs.send(new SQS.CreateQueueCommand({ QueueName: 'attrs' }));
    const read = async () => (await sqs.send(new SQS.GetQueueAttributesCommand({ QueueUrl, AttributeNames: ['All'] }))).Attributes;
    assert.equal((await read()).MessageRetentionPeriod, '345600');
    assert.equal((await read()).DelaySeconds, '0');
    await sqs.send(new SQS.SetQueueAttributesCommand({ QueueUrl, Attributes: { RedrivePolicy: '{"maxReceiveCount":3}' } }));
    assert.ok((await read()).RedrivePolicy);
    await sqs.send(new SQS.SetQueueAttributesCommand({ QueueUrl, Attributes: { RedrivePolicy: '' } }));
    assert.equal((await read()).RedrivePolicy, undefined);
  });

  it('finds a queue whatever host its URL names', async () => {
    const { QueueUrl } = await sqs.send(new SQS.CreateQueueCommand({ QueueName: 'hosts' }));
    const other = QueueUrl.replace(/^http:\/\/[^/]+/, 'http://mockcloud.example:4566');
    await sqs.send(new SQS.SendMessageCommand({ QueueUrl: other, MessageBody: 'hello' }));
    assert.equal((await sqs.send(new SQS.ReceiveMessageCommand({ QueueUrl }))).Messages[0].Body, 'hello');
  });
});

describe('SQS queue URLs with MOCKCLOUD_PUBLIC_URL', () => {
  it('start with the public address', async () => {
    process.env.MOCKCLOUD_PUBLIC_URL = 'http://mockcloud.example:4566/';
    const other = await startServer().finally(() => { delete process.env.MOCKCLOUD_PUBLIC_URL; });
    try {
      const { sqs: client } = makeClients(other.endpoint);
      const { QueueUrl } = await client.send(new SQS.CreateQueueCommand({ QueueName: 'q' }));
      assert.equal(QueueUrl, 'http://mockcloud.example:4566/000000000000/q');
    } finally {
      await other.close();
    }
  });
});

describe('IAM user read-back', () => {
  const UserName = 'worker';
  beforeEach(() => iam.send(new IAM.CreateUserCommand({ UserName, Path: '/runway/', Tags: [{ Key: 'env', Value: 'pr-1' }] })));

  it('returns path, id, tags and creation date', async () => {
    const { User } = await iam.send(new IAM.GetUserCommand({ UserName }));
    assert.equal(User.Path, '/runway/');
    assert.ok(User.UserId.startsWith('AIDA') && User.CreateDate instanceof Date && User.Arn.endsWith(':user/runway/worker'));
    assert.deepEqual(User.Tags, [{ Key: 'env', Value: 'pr-1' }]);
    await iam.send(new IAM.TagUserCommand({ UserName, Tags: [{ Key: 'owner', Value: 'alice' }] }));
    await iam.send(new IAM.UntagUserCommand({ UserName, TagKeys: ['env'] }));
    assert.deepEqual((await iam.send(new IAM.ListUserTagsCommand({ UserName }))).Tags, [{ Key: 'owner', Value: 'alice' }]);
  });

  it('knows the user that GetCallerIdentity reports', async () => {
    assert.ok((await iam.send(new IAM.GetUserCommand({ UserName: 'local' }))).User.Arn.endsWith(':user/local'));
  });

  it('stores inline policies and returns the document URL-encoded', async () => {
    const PolicyDocument = JSON.stringify({ Version: '2012-10-17', Statement: [{ Effect: 'Allow', Action: 's3:*', Resource: '*' }] });
    await iam.send(new IAM.PutUserPolicyCommand({ UserName, PolicyName: 'p', PolicyDocument }));
    const got = await iam.send(new IAM.GetUserPolicyCommand({ UserName, PolicyName: 'p' }));
    assert.equal(decodeURIComponent(got.PolicyDocument), PolicyDocument);
    assert.deepEqual((await iam.send(new IAM.ListUserPoliciesCommand({ UserName }))).PolicyNames, ['p']);
    await iam.send(new IAM.DeleteUserPolicyCommand({ UserName, PolicyName: 'p' }));
    await failsWith(iam.send(new IAM.GetUserPolicyCommand({ UserName, PolicyName: 'p' })), 'NoSuchEntityException');
  });

  it('attaches and detaches managed policies', async () => {
    const PolicyArn = 'arn:aws:iam::aws:policy/ReadOnlyAccess';
    await iam.send(new IAM.AttachUserPolicyCommand({ UserName, PolicyArn }));
    assert.deepEqual((await iam.send(new IAM.ListAttachedUserPoliciesCommand({ UserName }))).AttachedPolicies, [{ PolicyName: 'ReadOnlyAccess', PolicyArn }]);
    await iam.send(new IAM.DetachUserPolicyCommand({ UserName, PolicyArn }));
    assert.deepEqual((await iam.send(new IAM.ListAttachedUserPoliciesCommand({ UserName }))).AttachedPolicies, []);
  });

  it('lists, disables and deletes access keys', async () => {
    const { AccessKey: { AccessKeyId } } = await iam.send(new IAM.CreateAccessKeyCommand({ UserName }));
    const list = async () => (await iam.send(new IAM.ListAccessKeysCommand({ UserName }))).AccessKeyMetadata;
    assert.equal((await list())[0].AccessKeyId, AccessKeyId);
    assert.equal((await iam.send(new IAM.GetAccessKeyLastUsedCommand({ AccessKeyId }))).UserName, UserName);
    await iam.send(new IAM.UpdateAccessKeyCommand({ UserName, AccessKeyId, Status: 'Inactive' }));
    assert.equal((await list())[0].Status, 'Inactive');
    await iam.send(new IAM.DeleteAccessKeyCommand({ UserName, AccessKeyId }));
    assert.deepEqual(await list(), []);
    await failsWith(iam.send(new IAM.DeleteAccessKeyCommand({ UserName, AccessKeyId })), 'NoSuchEntityException');
  });

  it('answers with empty lists for what a user does not have', async () => {
    assert.deepEqual((await iam.send(new IAM.ListGroupsForUserCommand({ UserName }))).Groups, []);
    assert.deepEqual((await iam.send(new IAM.ListMFADevicesCommand({ UserName }))).MFADevices, []);
    assert.deepEqual((await iam.send(new IAM.ListSSHPublicKeysCommand({ UserName }))).SSHPublicKeys, []);
    assert.deepEqual((await iam.send(new IAM.ListSigningCertificatesCommand({ UserName }))).Certificates, []);
    await failsWith(iam.send(new IAM.GetLoginProfileCommand({ UserName })), 'NoSuchEntityException');
    await failsWith(iam.send(new IAM.DeleteLoginProfileCommand({ UserName })), 'NoSuchEntityException');
    // Terraform and Crossplane ask for this before they delete a user.
    assert.deepEqual((await iam.send(new IAM.ListVirtualMFADevicesCommand({ AssignmentStatus: 'Assigned' }))).VirtualMFADevices, []);
  });

  it('refuses to delete a user that still has keys', async () => {
    const { AccessKey: { AccessKeyId } } = await iam.send(new IAM.CreateAccessKeyCommand({ UserName }));
    await failsWith(iam.send(new IAM.DeleteUserCommand({ UserName })), 'DeleteConflictException');
    await iam.send(new IAM.DeleteAccessKeyCommand({ UserName, AccessKeyId }));
    await iam.send(new IAM.DeleteUserCommand({ UserName }));
    await failsWith(iam.send(new IAM.DeleteUserCommand({ UserName })), 'NoSuchEntityException');
  });
});

describe('IAM managed policy read-back', () => {
  it('can be created, read, attached and deleted', async () => {
    const PolicyDocument = JSON.stringify({ Version: '2012-10-17', Statement: [{ Effect: 'Allow', Action: 'sqs:*', Resource: '*' }] });
    const { Policy: { Arn: PolicyArn } } = await iam.send(new IAM.CreatePolicyCommand({
      PolicyName: 'work', Path: '/runway/', Description: 'only its own queue', PolicyDocument, Tags: [{ Key: 'env', Value: 'pr-1' }],
    }));
    const { Policy } = await iam.send(new IAM.GetPolicyCommand({ PolicyArn }));
    assert.equal(Policy.Path, '/runway/');
    assert.equal(Policy.Description, 'only its own queue');
    assert.deepEqual(Policy.Tags, [{ Key: 'env', Value: 'pr-1' }]);
    const { PolicyVersion } = await iam.send(new IAM.GetPolicyVersionCommand({ PolicyArn, VersionId: Policy.DefaultVersionId }));
    assert.equal(decodeURIComponent(PolicyVersion.Document), PolicyDocument);
    assert.equal((await iam.send(new IAM.ListPolicyVersionsCommand({ PolicyArn }))).Versions.length, 1);
    assert.equal((await iam.send(new IAM.ListPoliciesCommand({}))).Policies[0].Arn, PolicyArn);

    await iam.send(new IAM.TagPolicyCommand({ PolicyArn, Tags: [{ Key: 'owner', Value: 'alice' }] }));
    await iam.send(new IAM.UntagPolicyCommand({ PolicyArn, TagKeys: ['env'] }));
    assert.deepEqual((await iam.send(new IAM.ListPolicyTagsCommand({ PolicyArn }))).Tags, [{ Key: 'owner', Value: 'alice' }]);

    await iam.send(new IAM.CreateUserCommand({ UserName: 'worker' }));
    await iam.send(new IAM.AttachUserPolicyCommand({ UserName: 'worker', PolicyArn }));
    assert.equal((await iam.send(new IAM.ListEntitiesForPolicyCommand({ PolicyArn }))).PolicyUsers[0].UserName, 'worker');
    await failsWith(iam.send(new IAM.DeletePolicyCommand({ PolicyArn })), 'DeleteConflictException');
    await iam.send(new IAM.DetachUserPolicyCommand({ UserName: 'worker', PolicyArn }));
    await iam.send(new IAM.DeletePolicyCommand({ PolicyArn }));
    await failsWith(iam.send(new IAM.GetPolicyCommand({ PolicyArn })), 'NoSuchEntityException');
  });
});
