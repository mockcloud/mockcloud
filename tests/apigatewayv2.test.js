// tests/apigatewayv2.test.js
// API Gateway v2 (HTTP APIs): management API via the real SDK client, plus
// the actual invoke/data-plane (/_aws/execute-api/...) which synchronously
// runs a real Lambda function and proxies its response back over HTTP.
import { describe, it, beforeAll, afterAll, beforeEach } from 'vitest';
import assert from 'node:assert/strict';
import {
  CreateApiCommand, GetApiCommand, DeleteApiCommand,
  CreateIntegrationCommand, GetIntegrationCommand, DeleteIntegrationCommand,
  CreateRouteCommand,
  CreateStageCommand, GetStageCommand, DeleteStageCommand,
} from '@aws-sdk/client-apigatewayv2';
import { CreateFunctionCommand } from '@aws-sdk/client-lambda';
import { startServer } from './helpers/server.js';
import { makeClients } from './helpers/aws.js';

let server, apigatewayv2, lambda;
beforeAll(async () => { server = await startServer(); ({ apigatewayv2, lambda } = makeClients(server.endpoint)); });
afterAll(() => server.close());
beforeEach(() => server.resetStore());

function createFn(name, code) {
  return lambda.send(new CreateFunctionCommand({
    FunctionName: name,
    Runtime: 'nodejs20.x',
    Role: 'arn:aws:iam::000000000000:role/x',
    Handler: 'index.handler',
    Code: { ZipFile: Buffer.from(code) },
  }));
}

const ECHO_HANDLER = `
  exports.handler = async (event) => ({
    statusCode: 200,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path: event.rawPath, method: event.requestContext.http.method }),
  });
`;
const THROWING_HANDLER = "exports.handler = async () => { throw new Error('boom'); };";

// Wires API -> Integration ($default AWS_PROXY, payload format 2.0) ->
// Route ($default) -> Stage ($default, auto-deploy) for a given function —
// exactly the shape runway's jetstream/raptor Terraform templates produce.
async function wireDefaultApi(functionName, code) {
  const { FunctionArn } = await createFn(functionName, code);
  const { ApiId, ApiEndpoint } = await apigatewayv2.send(new CreateApiCommand({ Name: 'test-api', ProtocolType: 'HTTP' }));
  const invokeArn = `arn:aws:apigateway:us-east-1:lambda:path/2015-03-31/functions/${FunctionArn}/invocations`;
  const { IntegrationId } = await apigatewayv2.send(new CreateIntegrationCommand({
    ApiId, IntegrationType: 'AWS_PROXY', IntegrationUri: invokeArn, PayloadFormatVersion: '2.0',
  }));
  await apigatewayv2.send(new CreateRouteCommand({ ApiId, RouteKey: '$default', Target: `integrations/${IntegrationId}` }));
  await apigatewayv2.send(new CreateStageCommand({ ApiId, StageName: '$default', AutoDeploy: true }));
  return { ApiId, ApiEndpoint, IntegrationId };
}

describe('API Gateway v2', () => {
  it('CreateApi -> GetApi round-trip', async () => {
    const created = await apigatewayv2.send(new CreateApiCommand({ Name: 'my-api', ProtocolType: 'HTTP' }));
    assert.equal(created.Name, 'my-api');
    assert.equal(created.ProtocolType, 'HTTP');
    assert.ok(created.ApiEndpoint.includes('/_aws/execute-api/'));

    const got = await apigatewayv2.send(new GetApiCommand({ ApiId: created.ApiId }));
    assert.equal(got.ApiId, created.ApiId);
    assert.equal(got.ApiEndpoint, created.ApiEndpoint);
  });

  it('CreateIntegration echoes the invoke ARN and payload format back on GetIntegration', async () => {
    const { ApiId } = await apigatewayv2.send(new CreateApiCommand({ Name: 'api', ProtocolType: 'HTTP' }));
    const uri = 'arn:aws:apigateway:us-east-1:lambda:path/2015-03-31/functions/arn:aws:lambda:us-east-1:000000000000:function:fn/invocations';
    const created = await apigatewayv2.send(new CreateIntegrationCommand({
      ApiId, IntegrationType: 'AWS_PROXY', IntegrationUri: uri, PayloadFormatVersion: '2.0',
    }));
    const got = await apigatewayv2.send(new GetIntegrationCommand({ ApiId, IntegrationId: created.IntegrationId }));
    assert.equal(got.IntegrationUri, uri);
    assert.equal(got.PayloadFormatVersion, '2.0');
    assert.equal(got.IntegrationType, 'AWS_PROXY');
  });

  it('CreateRoute with $default', async () => {
    const { ApiId } = await apigatewayv2.send(new CreateApiCommand({ Name: 'api', ProtocolType: 'HTTP' }));
    const route = await apigatewayv2.send(new CreateRouteCommand({ ApiId, RouteKey: '$default', Target: 'integrations/abc' }));
    assert.equal(route.RouteKey, '$default');
    assert.equal(route.Target, 'integrations/abc');
  });

  it('CreateStage with AutoDeploy, and GetStage round-trips the literal "$default" name', async () => {
    // "$default" is exactly the kind of stage name real Terraform/SDK calls
    // percent-encode on the wire (%24default) for GET/PATCH/DELETE, even
    // though it arrives un-encoded in the CreateStage JSON body — regression
    // coverage for that URL-decoding mismatch.
    const { ApiId } = await apigatewayv2.send(new CreateApiCommand({ Name: 'api', ProtocolType: 'HTTP' }));
    const created = await apigatewayv2.send(new CreateStageCommand({ ApiId, StageName: '$default', AutoDeploy: true }));
    assert.equal(created.StageName, '$default');
    assert.equal(created.AutoDeploy, true);

    const got = await apigatewayv2.send(new GetStageCommand({ ApiId, StageName: '$default' }));
    assert.equal(got.StageName, '$default');
    assert.equal(got.AutoDeploy, true);
  });

  it('deletes cleanly — Api, Integration, and $default Stage 404 afterward', async () => {
    const { ApiId } = await apigatewayv2.send(new CreateApiCommand({ Name: 'api', ProtocolType: 'HTTP' }));
    const { IntegrationId } = await apigatewayv2.send(new CreateIntegrationCommand({
      ApiId, IntegrationType: 'AWS_PROXY', IntegrationUri: 'x', PayloadFormatVersion: '2.0',
    }));
    await apigatewayv2.send(new DeleteIntegrationCommand({ ApiId, IntegrationId }));
    await assert.rejects(() => apigatewayv2.send(new GetIntegrationCommand({ ApiId, IntegrationId })));

    await apigatewayv2.send(new CreateStageCommand({ ApiId, StageName: '$default', AutoDeploy: true }));
    await apigatewayv2.send(new DeleteStageCommand({ ApiId, StageName: '$default' }));
    await assert.rejects(() => apigatewayv2.send(new GetStageCommand({ ApiId, StageName: '$default' })));

    await apigatewayv2.send(new DeleteApiCommand({ ApiId }));
    await assert.rejects(() => apigatewayv2.send(new GetApiCommand({ ApiId })));
  });

  it('invokes a real Lambda end-to-end through the $default route', async () => {
    const { ApiEndpoint } = await wireDefaultApi('echo-fn', ECHO_HANDLER);
    const res = await fetch(`${ApiEndpoint}/$default/hello/world`);
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.equal(body.path, '/hello/world');
    assert.equal(body.method, 'GET');
  });

  it('maps a throwing Lambda to a 502', async () => {
    const { ApiEndpoint } = await wireDefaultApi('boom-fn', THROWING_HANDLER);
    const res = await fetch(`${ApiEndpoint}/$default/anything`);
    assert.equal(res.status, 502);
  });
});
