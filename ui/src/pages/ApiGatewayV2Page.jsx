import React, { useState, useEffect, useCallback } from 'react';
import { Button, Card, Empty, Stat, Breadcrumb, Spinner, relTime } from '../components/UI.jsx';
import * as Icons from '../components/Icons.jsx';
import { api } from '../api.js';

function CopyField({ value }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try { await navigator.clipboard.writeText(value); setCopied(true); setTimeout(() => setCopied(false), 1500); }
    catch { /* clipboard unavailable — no-op */ }
  };
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
      <span className="mono" style={{ fontSize: 12.5, wordBreak: 'break-all' }}>{value}</span>
      <button className="icon-btn" title="Copy" onClick={copy} style={{ flexShrink: 0 }}>
        {copied ? <Icons.IconCheck size={13} /> : <Icons.IconCopy size={13} />}
      </button>
    </div>
  );
}

export function ApiGatewayV2Page({ pushToast }) {
  const [apis, setApis] = useState([]);
  const [sel, setSel] = useState(null);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try { const d = await api.apigatewayv2.apis(); setApis(d.apis || []); }
    catch (e) { pushToast({ kind: 'err', title: 'API Gateway error', body: e.message }); }
    finally { setLoading(false); }
  }, []);

  useEffect(() => { load(); const t = setInterval(load, 5000); return () => clearInterval(t); }, [load]);

  const deleteApi = useCallback(async (apiId, name, e) => {
    e.stopPropagation();
    if (!confirm(`Delete API "${name}"? This also removes its integrations, routes, and stages.`)) return;
    try { await api.apigatewayv2.delete(apiId); pushToast({ kind: 'ok', title: 'API deleted', body: name }); load(); }
    catch (e) { pushToast({ kind: 'err', title: 'Delete failed', body: e.message }); }
  }, [load]);

  if (sel) return <ApiDetail apiId={sel} onBack={() => { setSel(null); load(); }} pushToast={pushToast} />;

  const totalIntegrations = apis.reduce((s, a) => s + (a.integrationCount || 0), 0);
  const totalRoutes = apis.reduce((s, a) => s + (a.routeCount || 0), 0);

  return (
    <>
      <Breadcrumb items={['Console Home', 'API Gateway', 'APIs']} />
      <div className="page">
        <div className="page-header">
          <div className="page-title-row">
            <div className="service-icon"><Icons.IconCloud size={20} /></div>
            <div>
              <h1 className="page-title">API Gateway</h1>
              <p className="page-subtitle">HTTP APIs, backed by real Lambda invocations — provisioned via Terraform or the AWS SDK</p>
            </div>
          </div>
          <div className="page-actions">
            <Button icon={Icons.IconRefresh} onClick={load}>Refresh</Button>
          </div>
        </div>

        <div className="stats-row">
          <Stat label="APIs" value={apis.length} />
          <Stat label="Integrations" value={totalIntegrations} />
          <Stat label="Routes" value={totalRoutes} />
        </div>

        <Card title="APIs" count={apis.length} bodyPad={false}>
          {apis.length === 0 ? (
            <Empty icon={Icons.IconCloud} title="No APIs yet"
              message="Provisioned via Terraform (aws_apigatewayv2_api) or the AWS SDK — nothing here yet." />
          ) : (
            <div className="tbl-wrap">
              <table className="tbl">
                <thead><tr>
                  <th>Name</th><th>Protocol</th><th>Endpoint</th>
                  <th>Integrations</th><th>Routes</th><th>Stages</th><th>Created</th><th></th>
                </tr></thead>
                <tbody>
                  {apis.map(a => (
                    <tr key={a.apiId} onClick={() => setSel(a.apiId)} style={{ cursor: 'pointer' }}>
                      <td>
                        <div style={{ display: 'flex', flexDirection: 'column' }}>
                          <span style={{ fontWeight: 500 }}>{a.name}</span>
                          <span className="mono muted" style={{ fontSize: 11.5 }}>{a.apiId}</span>
                        </div>
                      </td>
                      <td>{a.protocolType}</td>
                      <td className="mono muted" style={{ maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{a.apiEndpoint}</td>
                      <td className="mono">{a.integrationCount}</td>
                      <td className="mono">{a.routeCount}</td>
                      <td className="mono">{a.stageCount}</td>
                      <td className="mono muted">{relTime(a.createdDate ? Date.parse(a.createdDate) : undefined)}</td>
                      <td style={{ textAlign: 'right' }}>
                        <button className="btn btn-ghost btn-sm" onClick={e => deleteApi(a.apiId, a.name, e)}>Remove</button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {loading && <div className="muted" style={{ padding: '8px 16px', fontSize: 12, display: 'flex', alignItems: 'center', gap: 6 }}><Spinner size={12} /> Refreshing…</div>}
        </Card>
      </div>
    </>
  );
}

function ApiDetail({ apiId, onBack, pushToast }) {
  const [detail, setDetail] = useState(null);
  const [tab, setTab] = useState('integrations');

  const load = useCallback(() => {
    api.apigatewayv2.api(apiId).then(setDetail).catch(e => pushToast({ kind: 'err', title: 'Load failed', body: e.message }));
  }, [apiId]);

  useEffect(() => { load(); }, [load]);

  if (!detail) return <div className="page" style={{ padding: 40, display: 'flex', alignItems: 'center', gap: 8 }}><Spinner />Loading…</div>;

  const integrations = detail.integrations || [];
  const routes = detail.routes || [];
  const stages = detail.stages || [];
  const firstStage = stages[0]?.stageName || '$default';

  return (
    <>
      <Breadcrumb items={['Console Home', { label: 'API Gateway', onClick: onBack }, { label: 'APIs', onClick: onBack }, detail.name]} />
      <div className="page">
        <div className="page-header">
          <div className="page-title-row">
            <div className="service-icon"><Icons.IconCloud size={20} /></div>
            <div>
              <h1 className="page-title">{detail.name}</h1>
              <p className="page-subtitle">{detail.protocolType} · {integrations.length} integration{integrations.length === 1 ? '' : 's'} · {routes.length} route{routes.length === 1 ? '' : 's'}</p>
            </div>
          </div>
          <div className="page-actions">
            <Button onClick={onBack}>Back</Button>
            <Button icon={Icons.IconRefresh} onClick={load}>Refresh</Button>
          </div>
        </div>

        <Card title="Invoke endpoint">
          <CopyField value={detail.apiEndpoint} />
          <p className="muted" style={{ fontSize: 12, marginTop: 8 }}>
            Stage-independent, like real AWS — append <span className="mono">/{'{stage}'}</span> yourself.
          </p>
        </Card>

        <div className="tabs">
          {['integrations', 'routes', 'stages'].map(t => (
            <button key={t} className={`tab ${tab === t ? 'active' : ''}`} onClick={() => setTab(t)}>
              {t.charAt(0).toUpperCase() + t.slice(1)}
            </button>
          ))}
        </div>

        {tab === 'integrations' && (
          integrations.length === 0
            ? <Empty icon={Icons.IconCloud} title="No integrations" message="Create an AWS_PROXY integration pointed at a Lambda function." />
            : <Card title="Integrations" count={integrations.length} bodyPad={false}>
                <div className="tbl-wrap">
                  <table className="tbl">
                    <thead><tr><th>Integration ID</th><th>Type</th><th>Payload format</th><th>Timeout</th><th>Target</th></tr></thead>
                    <tbody>
                      {integrations.map(i => (
                        <tr key={i.integrationId}>
                          <td className="mono">{i.integrationId}</td>
                          <td>{i.integrationType}</td>
                          <td className="mono">{i.payloadFormatVersion}</td>
                          <td className="mono">{i.timeoutInMillis} ms</td>
                          <td className="mono muted" style={{ maxWidth: 320, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{i.integrationUri}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </Card>
        )}

        {tab === 'routes' && (
          routes.length === 0
            ? <Empty icon={Icons.IconCloud} title="No routes" message="Create a route (e.g. $default) targeting an integration." />
            : <Card title="Routes" count={routes.length} bodyPad={false}>
                <table className="tbl">
                  <thead><tr><th>Route key</th><th>Target</th><th>Authorization</th><th>API key required</th></tr></thead>
                  <tbody>
                    {routes.map(r => (
                      <tr key={r.routeId}>
                        <td className="mono">{r.routeKey}</td>
                        <td className="mono muted">{r.target}</td>
                        <td>{r.authorizationType}</td>
                        <td>{r.apiKeyRequired ? 'Yes' : 'No'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </Card>
        )}

        {tab === 'stages' && (
          stages.length === 0
            ? <Empty icon={Icons.IconCloud} title="No stages" message="Create a stage (e.g. $default) to deploy this API." />
            : <Card title="Stages" count={stages.length} bodyPad={false}>
                <table className="tbl">
                  <thead><tr><th>Stage name</th><th>Auto-deploy</th><th>Created</th></tr></thead>
                  <tbody>
                    {stages.map(s => (
                      <tr key={s.stageName}>
                        <td className="mono">{s.stageName}</td>
                        <td>{s.autoDeploy ? 'Yes' : 'No'}</td>
                        <td className="mono muted">{relTime(s.createdDate ? Date.parse(s.createdDate) : undefined)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </Card>
        )}

        {integrations.length > 0 && routes.length > 0 && (
          <Card title="Try it">
            <CopyField value={`curl ${detail.apiEndpoint}/${firstStage}/`} />
          </Card>
        )}
      </div>
    </>
  );
}
