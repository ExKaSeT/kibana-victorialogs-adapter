import { createServer, request } from 'node:http';
import { performance } from 'node:perf_hooks';
import { pathToFileURL } from 'node:url';
import { Transform, pipeline } from 'node:stream';

const lanes = new Set(['baseline', 'candidate', 'native']);

export async function trafficRequests(base, lane = 'candidate') {
  const url = new URL('/_traffic', base);
  url.searchParams.set('lane', lane);
  const response = await fetch(url, { signal: AbortSignal.timeout(10_000) });
  if (!response.ok) throw new Error(`read VictoriaLogs traffic: HTTP ${response.status}`);
  return (await response.json()).requests;
}

class TrafficCounter extends Transform {
  #partial = false;

  constructor(record, done) {
    super();
    this.record = record;
    this.done = done;
  }

  _transform(chunk, _encoding, callback) {
    this.record.bytes += chunk.length;
    if (this.record.path === '/select/logsql/query') {
      let offset = 0;
      for (let newline; (newline = chunk.indexOf(10, offset)) >= 0; offset = newline + 1) {
        if (this.#partial || newline > offset) this.record.rows++;
        this.#partial = false;
      }
      this.#partial ||= offset < chunk.length;
    }
    callback(null, chunk);
  }

  _flush(callback) {
    if (this.#partial) this.record.rows++;
    this.done(this.record);
    callback();
  }
}

function handleTraffic(upstream, records, incoming, outgoing) {
  const url = new URL(incoming.url, 'http://vl-traffic');
  if (incoming.method === 'GET' && url.pathname === '/_traffic') {
    const lane = url.searchParams.get('lane');
    outgoing.setHeader('content-type', 'application/json');
    outgoing.end(JSON.stringify({ requests: records[lane] ?? [] }));
    return;
  }
  const [, lane, ...parts] = url.pathname.split('/');
  if (!lanes.has(lane)) {
    outgoing.writeHead(404).end();
    return;
  }
  const started = performance.now();
  const path = '/' + parts.join('/');
  const target = new URL(path + url.search, upstream);
  const headers = { ...incoming.headers, host: target.host };
  // Measure identity-encoded bytes so byte and NDJSON row counts describe one stream.
  delete headers['accept-encoding'];
  const query = request(target, { method: incoming.method, headers }, (response) => {
    outgoing.writeHead(response.statusCode, response.headers);
    const record = {
      path, status: response.statusCode, rows: 0, bytes: 0,
      query: url.searchParams.get('query'),
      start: url.searchParams.get('start'), end: url.searchParams.get('end'),
      accountID: headers.accountid, projectID: headers.projectid,
      limit: url.searchParams.get('limit'),
    };
    const count = new TrafficCounter(record, (finished) => {
      records[lane].push({ ...finished, elapsedMs: performance.now() - started });
    });
    pipeline(response, count, outgoing, () => {});
  });
  query.on('error', (error) => {
    if (outgoing.headersSent) outgoing.destroy(error);
    else outgoing.writeHead(502).end(error.message);
  });
  outgoing.on('close', () => {
    if (!outgoing.writableFinished) query.destroy();
  });
  incoming.pipe(query);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const upstream = process.env.COMPAT_VL_UPSTREAM ?? 'http://victorialogs:9428';
  const records = Object.fromEntries([...lanes].map((lane) => [lane, []]));
  createServer((incoming, outgoing) => handleTraffic(upstream, records, incoming, outgoing)).listen(8080);
}
