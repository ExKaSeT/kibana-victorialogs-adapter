// Isolated test double. Keep aggregate counts only, never request or response content.
import { createServer, request } from 'node:http';

const steps = [];
let searches = 0, queryMs = 0, queries = 0;
createServer((req, res) => {
  if (/\/_async_search(?:\?|$)/.test(req.url)) searches++;
  const target = new URL('http://adapter:9200');
  const incoming = new URL(req.url, target);
  target.pathname = incoming.pathname;
  target.search = incoming.search;
  forward(req, res, target);
}).listen(9200);

let mode = 'ok';
let calls = 0, active = 0, cancelled = 0, budgeted = 0;
createServer((req, res) => {
  const url = new URL('http://victorialogs:9428');
  const incoming = new URL(req.url, url);
  url.pathname = incoming.pathname;
  url.search = incoming.search;
  if (url.pathname === '/_test') {
    const next = url.searchParams.get('mode');
    if (['ok', 'timeout', 'hold', 'natural'].includes(next)) mode = next;
    res.end(JSON.stringify({ calls, active, cancelled, budgeted, searches, queryMs, queries, steps }));
    return;
  }
  if (url.pathname === '/select/logsql/query') {
    queries++;
    const start = performance.now();
    const step = { id: queries, start, kind: url.searchParams.get('query')?.includes('stats by (_time:') ? 'hist' : 'rows' };
    steps.push(step);
    res.on('close', () => {
      step.end = performance.now();
      step.status = res.writableFinished ? res.statusCode : 'cancelled';
      queryMs += step.end - start;
    });
  }
  const histogram = url.pathname === '/select/logsql/query' &&
    url.searchParams.get('query')?.includes('stats by (_time:');
  if (histogram) {
    calls++;
    active++;
    res.on('close', () => {
      active--;
      if (!res.writableFinished) cancelled++;
    });
    if (url.searchParams.has('timeout')) budgeted++;
    if (mode === 'natural') {
      // Exercise the real server cap on isolated data, without a timeout hint.
      url.search = '';
      req.headers.accountid = '3571';
      req.headers.projectid = '1';
      const work = Array.from({ length: 96 }, (_, i) => 'NOT _msg:~"^.*[a-z][' + (i % 10) + '][0-9]$"');
      url.searchParams.set('query', work.join(' AND ') + ' | stats by (_time:1h) count() as count');
    }
    if (mode === 'timeout') url.searchParams.set('timeout', '1ns');
    if (mode === 'hold') {
      // Only stall the next call. Another tab or a retry will complete normally.
      mode = 'ok';
      const guard = setTimeout(() => res.destroy(), 90000);
      res.on('close', () => clearTimeout(guard));
      return;
    }
  }
  forward(req, res, url);
}).listen(8080);

function forward(req, res, url) {
  const upstream = request(url, { method: req.method, headers: { ...req.headers, host: url.host } },
    response => {
      res.writeHead(response.statusCode, response.headers);
      response.pipe(res);
    });
  upstream.on('error', () => res.destroy());
  res.on('close', () => upstream.destroy());
  req.pipe(upstream);
}
