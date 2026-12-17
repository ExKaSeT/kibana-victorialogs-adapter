// R11 observation proxy. Real requests are forwarded immediately.
// The only intervention is a per-query timeout in A or B, on the heavy histogram.
import { createServer, request } from 'node:http';

let mode = 'control';
const steps = [], searches = [];
const isHeavy = query => query.includes('r11-heavy') && query.includes('payload');
const isHistogram = query => isHeavy(query) && query.includes('stats by (_time:');

function forward(req, res, target, record, body) {
  const upstream = request(target, { method: req.method, headers: { ...req.headers, host: target.host } }, response => {
    if (record) {
      record.headersAt = Date.now();
      record.status = response.statusCode;
      record.vlDuration = response.headers['vl-request-duration-seconds'];
    }
    res.writeHead(response.statusCode, response.headers);
    response.pipe(res);
  });
  upstream.on('error', error => {
    if (record) record.upstreamError = error.code;
    res.destroy();
  });
  res.on('close', () => {
    if (record) {
      record.end = Date.now();
      record.complete = res.writableFinished;
    }
    upstream.destroy();
  });
  if (body !== undefined) upstream.end(body);
  else req.pipe(upstream);
}

createServer(async (req, res) => {
  const target = new URL(req.url, 'http://adapter:9200');
  if (target.pathname.endsWith('/_async_search') && req.method === 'POST') {
    try {
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const body = Buffer.concat(chunks);
      const text = body.toString();
      const heavy = isHeavy(text) && text.includes('date_histogram');
      const record = { mode, start: Date.now(), heavy, path: target.pathname,
        originalTimeout: target.searchParams.get('timeout') };
      if (heavy) {
        try { record.bodyTimeout = JSON.parse(text).timeout; } catch {}
        if (mode === 'B') target.searchParams.set('timeout', '2500ms');
      }
      record.timeout = target.searchParams.get('timeout');
      searches.push(record);
      forward(req, res, target, record, body);
    } catch { res.destroy(); }
  } else forward(req, res, target);
}).listen(9200);

createServer((req, res) => {
  const target = new URL(req.url, 'http://victorialogs:9428');
  if (target.pathname === '/_r11') {
    const next = target.searchParams.get('mode');
    if (['control', 'A', 'B', 'C', 'D'].includes(next)) mode = next;
    res.setHeader('content-type', 'application/json');
    res.end(JSON.stringify({ mode, steps, searches }));
    return;
  }
  let record;
  if (target.pathname === '/select/logsql/query') {
    const query = target.searchParams.get('query') ?? '';
    const heavy = isHistogram(query);
    record = { mode, start: Date.now(), query, heavy,
      startBound: target.searchParams.get('start'), endBound: target.searchParams.get('end'),
      originalTimeout: target.searchParams.get('timeout') };
    if (heavy && mode === 'A') target.searchParams.set('timeout', '3s');
    if (heavy && mode === 'B') target.searchParams.set('timeout', '25s');
    record.timeout = target.searchParams.get('timeout');
    steps.push(record);
  }
  forward(req, res, target, record);
}).listen(8080);
