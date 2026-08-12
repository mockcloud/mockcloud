// tests/iam-instance-profile.test.js
// CreateInstanceProfile/GetInstanceProfile/AddRoleToInstanceProfile/
// RemoveRoleFromInstanceProfile/DeleteInstanceProfile/ListInstanceProfilesForRole
// were entirely unimplemented (fell through to the S3 default handler), which
// broke every aws_iam_instance_profile Terraform resource. Also regression-
// covers the list-serialization XML bug where GetInstanceProfile's nested
// Roles list used <Role> (the type-name wrapper CreateRole/GetRole use for a
// single object) instead of AWS's list convention of wrapping each item in a
// generic <member> tag — the AWS SDK silently parses an empty Roles array
// when that's wrong, so asserting on `Roles[0]` here is the actual regression
// check, not just "no error thrown".
import { describe, it, beforeAll, afterAll, beforeEach } from 'vitest';
import assert from 'node:assert/strict';
import {
  CreateRoleCommand,
  CreateInstanceProfileCommand,
  GetInstanceProfileCommand,
  AddRoleToInstanceProfileCommand,
  RemoveRoleFromInstanceProfileCommand,
  DeleteInstanceProfileCommand,
  ListInstanceProfilesForRoleCommand,
} from '@aws-sdk/client-iam';
import { startServer } from './helpers/server.js';
import { makeClients } from './helpers/aws.js';

let server, iam;

const assumeRolePolicy = JSON.stringify({
  Version: '2012-10-17',
  Statement: [{ Effect: 'Allow', Principal: { Service: 'ec2.amazonaws.com' }, Action: 'sts:AssumeRole' }],
});

beforeAll(async () => {
  server = await startServer();
  ({ iam } = makeClients(server.endpoint));
});

afterAll(() => server.close());
beforeEach(() => server.resetStore());

describe('IAM Instance Profiles', () => {
  it('CreateInstanceProfile returns an empty Roles list', async () => {
    const res = await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'empty-profile' }));
    assert.equal(res.InstanceProfile.InstanceProfileName, 'empty-profile');
    assert.ok(res.InstanceProfile.Arn.includes('instance-profile/empty-profile'));
    assert.deepEqual(res.InstanceProfile.Roles, []);
  });

  it('CreateInstanceProfile twice returns EntityAlreadyExists', async () => {
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'dup-profile' }));
    await assert.rejects(
      () => iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'dup-profile' })),
      /EntityAlreadyExists/
    );
  });

  it('GetInstanceProfile on a missing profile returns NoSuchEntity', async () => {
    await assert.rejects(
      () => iam.send(new GetInstanceProfileCommand({ InstanceProfileName: 'does-not-exist' })),
      /NoSuchEntity/
    );
  });

  it('AddRoleToInstanceProfile nests the full role in GetInstanceProfile (not an empty list)', async () => {
    await iam.send(new CreateRoleCommand({ RoleName: 'web-role', AssumeRolePolicyDocument: assumeRolePolicy }));
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'web-profile' }));
    await iam.send(new AddRoleToInstanceProfileCommand({ InstanceProfileName: 'web-profile', RoleName: 'web-role' }));

    const res = await iam.send(new GetInstanceProfileCommand({ InstanceProfileName: 'web-profile' }));
    assert.equal(res.InstanceProfile.Roles.length, 1, 'role should appear nested in the profile');
    assert.equal(res.InstanceProfile.Roles[0].RoleName, 'web-role');
    assert.ok(res.InstanceProfile.Roles[0].Arn.includes('role/web-role'));
  });

  it('AddRoleToInstanceProfile on a missing profile returns NoSuchEntity', async () => {
    await iam.send(new CreateRoleCommand({ RoleName: 'orphan-role', AssumeRolePolicyDocument: assumeRolePolicy }));
    await assert.rejects(
      () => iam.send(new AddRoleToInstanceProfileCommand({ InstanceProfileName: 'no-such-profile', RoleName: 'orphan-role' })),
      /NoSuchEntity/
    );
  });

  it('AddRoleToInstanceProfile with a missing role returns NoSuchEntity', async () => {
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'role-missing-profile' }));
    await assert.rejects(
      () => iam.send(new AddRoleToInstanceProfileCommand({ InstanceProfileName: 'role-missing-profile', RoleName: 'no-such-role' })),
      /NoSuchEntity/
    );
  });

  it('RemoveRoleFromInstanceProfile clears the nested role', async () => {
    await iam.send(new CreateRoleCommand({ RoleName: 'removable-role', AssumeRolePolicyDocument: assumeRolePolicy }));
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'removable-profile' }));
    await iam.send(new AddRoleToInstanceProfileCommand({ InstanceProfileName: 'removable-profile', RoleName: 'removable-role' }));
    await iam.send(new RemoveRoleFromInstanceProfileCommand({ InstanceProfileName: 'removable-profile', RoleName: 'removable-role' }));

    const res = await iam.send(new GetInstanceProfileCommand({ InstanceProfileName: 'removable-profile' }));
    assert.deepEqual(res.InstanceProfile.Roles, []);
  });

  it('DeleteInstanceProfile removes it (subsequent Get returns NoSuchEntity)', async () => {
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'deletable-profile' }));
    await iam.send(new DeleteInstanceProfileCommand({ InstanceProfileName: 'deletable-profile' }));
    await assert.rejects(
      () => iam.send(new GetInstanceProfileCommand({ InstanceProfileName: 'deletable-profile' })),
      /NoSuchEntity/
    );
  });

  it('DeleteInstanceProfile on a non-existent profile does not throw (idempotent, matches destroy)', async () => {
    await assert.doesNotReject(
      () => iam.send(new DeleteInstanceProfileCommand({ InstanceProfileName: 'never-existed' }))
    );
  });

  it('ListInstanceProfilesForRole reflects profiles dynamically (not a hardcoded empty list)', async () => {
    await iam.send(new CreateRoleCommand({ RoleName: 'listed-role', AssumeRolePolicyDocument: assumeRolePolicy }));
    await iam.send(new CreateInstanceProfileCommand({ InstanceProfileName: 'listed-profile' }));
    await iam.send(new AddRoleToInstanceProfileCommand({ InstanceProfileName: 'listed-profile', RoleName: 'listed-role' }));

    const res = await iam.send(new ListInstanceProfilesForRoleCommand({ RoleName: 'listed-role' }));
    assert.equal(res.InstanceProfiles.length, 1);
    assert.equal(res.InstanceProfiles[0].InstanceProfileName, 'listed-profile');
  });
});
