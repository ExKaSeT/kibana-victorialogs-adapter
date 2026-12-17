// Supplemental observations after a timeout or transport cancellation.
// Run inside the existing fault container; this starts no search and changes no arguments.
const fault = 'http://127.0.0.1:8080';
const vl = 'http://victorialogs:9428';
const seen = new Set();
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const until = Date.now() + 600000;
while (Date.now() < until) {
  try {
    const state = await (await fetch(fault + '/_r11')).json();
    for (const step of state.steps.filter(s => s.heavy && ['A','B','C','D'].includes(s.mode))) {
      const trigger = step.mode === 'A' ? step.start + 3000 :
        step.end && !step.complete ? step.end : undefined;
      if (!trigger) continue;
      for (const offset of [400, 2000, 5000]) {
        const key = step.start + ':' + offset;
        if (seen.has(key) || Date.now() < trigger + offset) continue;
        seen.add(key);
        if (Date.now() > trigger + offset + 800) continue;
        const before = Date.now();
        const metrics = await (await fetch(vl + '/metrics')).text();
        const profile = await fetch(vl + '/debug/pprof/goroutine?debug=2');
        const text = await profile.text();
        console.log(JSON.stringify({ mode: step.mode, queryStart: step.start, trigger, offset,
          before, at: Date.now(), profileStatus: profile.status,
          metrics: metrics.split('\n').filter(l => /^(vl_concurrent_select_current|process_cpu_seconds_total|vl_http_request_duration_seconds_count\{path="\/select\/logsql\/query"|vl_slow_queries_total)/.test(l)),
          profile: text }));
      }
    }
  } catch (error) { console.log(JSON.stringify({ error: error.message, at: Date.now() })); }
  await delay(100);
}
