import assert from 'node:assert/strict';
import { ndjson, rawRequest, request, waitUntil } from './fixture.mjs';
import { compareREST } from './rest-case.mjs';

export const tenantIsolationSource = {
  file: 'docs/SETUP.md',
  variant: 'adapter-specific',
  note: 'The spec requires isolation per msearch item. Elasticsearch msearch tests cover index routing; PROXY_TENANTS is specific to this adapter.',
};

const sources = [
  { index: 'compat-tenant-a', tenant: '35', project: '1', eventID: 'tenant-a-event' },
  { index: 'compat-tenant-b', tenant: '35', project: '2', eventID: 'tenant-b-event' },
];
const fallback = { tenant: '0', project: '0', eventID: 'default-tenant-decoy' };
const fixtureTag = 'kvl-tenant-isolation';
const sameQuery = { size: 10, query: { term: { fixture: fixtureTag } } };
const path = '/_msearch';
const headers = { 'content-type': 'application/x-ndjson' };
// Each result must follow the index on its own NDJSON header, including when
// the request switches back to a tenant it queried earlier in the same batch.
const order = [sources[0], sources[1], sources[0]];
const body = ndjson(order.flatMap(({ index }) => [{ index }, sameQuery]));
const expectedHit = ({ eventID }) => ({ total: 1, eventIDs: [eventID] });
const expectations = { direct: sources.map(expectedHit), batch: order.map(expectedHit) };

async function seedReference(elasticsearch) {
  for (const { index, eventID } of sources) {
    const exists = await rawRequest(elasticsearch, `/${index}`, { method: 'HEAD' });
    if (exists.status === 404) {
      await request(elasticsearch, `/${index}`, {
        method: 'PUT',
        body: { mappings: { properties: { fixture: { type: 'keyword' }, event_id: { type: 'keyword' } } } },
      });
    } else {
      assert.ok(exists.ok, `Elasticsearch fixture lookup: HTTP ${exists.status}`);
    }
    await request(elasticsearch, `/${index}/_doc/${eventID}?refresh=wait_for`, {
      method: 'PUT',
      body: { event_id: eventID, fixture: fixtureTag },
    });
  }
}

async function seedCandidate(victorialogs) {
  const query = new URLSearchParams({ query: `fixture:"${fixtureTag}"` });
  for (const { tenant, project, eventID } of [...sources, fallback]) {
    const tenantHeaders = { AccountID: tenant, ProjectID: project };
    const read = async () => {
      const result = await rawRequest(victorialogs, '/select/logsql/query?' + query, { headers: tenantHeaders });
      assert.ok(result.ok, `VictoriaLogs fixture lookup: HTTP ${result.status}: ${result.text}`);
      return result.text.trim().split('\n').filter(Boolean).map((line) => JSON.parse(line).event_id);
    };
    if ((await read()).length === 0) {
      const result = await rawRequest(victorialogs, '/insert/jsonline', {
        method: 'POST',
        headers: { ...headers, ...tenantHeaders },
        body: ndjson([{ _time: '2026-02-01T00:00:00Z', _msg: eventID, event_id: eventID, fixture: fixtureTag }]),
      });
      assert.ok(result.ok, `VictoriaLogs fixture ingest: HTTP ${result.status}: ${result.text}`);
    }
    await waitUntil(`VictoriaLogs fixture for tenant ${tenant}:${project}`, 15_000, async () => {
      assert.deepEqual(await read(), [eventID]);
    });
  }
}

function observeItem({ hits, error }) {
  return error ? { error } : {
    total: hits?.total?.value,
    eventIDs: hits?.hits?.map((hit) => hit._source?.event_id) ?? null,
  };
}

const directRequests = sources.map(({ index }) => ({ method: 'POST', path: `/${index}/_search`, body: sameQuery }));
const batchRequest = { path, method: 'POST', headers, body };

async function observe(base) {
  const direct = await Promise.all(directRequests.map(async (search) =>
    observeItem(await request(base, search.path, search))));
  const answer = await request(base, path, batchRequest);
  return { direct, batch: answer.responses.map(observeItem) };
}

export function tenantIsolation({ elasticsearch, adapter, victorialogs }) {
  return compareREST({
    setupBaseline: () => seedReference(elasticsearch),
    setupCandidate: () => seedCandidate(victorialogs),
    runBaseline: () => observe(elasticsearch),
    runCandidate: () => observe(adapter),
    expectations,
    requests: [...directRequests, batchRequest],
  });
}
