// R16: independent synthetic visibility and pagination probe, serialized cases.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { appendFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { defineLogMappings, ndjson, rawRequest, waitUntil } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const vl = 'http://victorialogs:9428';
const adapter = 'http://adapter:9200';
const traffic = 'http://vl-traffic:8080';
const output = '/artifacts/r16-' + Date.now() + '.jsonl';
const pageSize = 7;
const epoch = Date.UTC(2026, 1, 1);
const same = (a,b) => JSON.stringify(a) === JSON.stringify(b);
const iso = n => new Date(n).toISOString();
const quote = JSON.stringify;
let serial = process.argv.includes("--supplemental") ? 200 : 0, traceOffset = 0;
const save = (type, data) => appendFileSync(output, JSON.stringify({ type, at: Date.now(), ...data }) + '\n');
const summary = [];

function identity(row) {
  return row._id || createHash('sha256').update(Object.keys(row).sort().map(k => k + ':' + row[k] + '|').join('')).digest('hex').slice(0,16);
}
function docKey(index, id) {
  let h = 14695981039346656037n;
  for (const byte of Buffer.from(index + '\0' + id)) h = BigInt.asUintN(64, (h ^ BigInt(byte)) * 1099511628211n);
  return Number(h & ((1n << 53n) - 1n));
}
const compact = rows => rows.map(r => ({ seq: r.seq, id: identity(r), time: r._time, assigned: !!r._id }));
const bySeq = rows => compact(rows).sort((a,b) => a.seq.localeCompare(b.seq));
function bucket(rows) {
  const values = {};
  for (const r of rows) {
    const key = Math.floor(Date.parse(r._time)/10000)*10000;
    values[key] = (values[key] ?? 0) + 1;
  }
  return Object.entries(values).map(([k,v])=>[Number(k),v]).sort((a,b)=>a[0]-b[0]);
}
function fixture(mode, tied, direction, rep, variant) {
  const index = process.argv.includes('--supplemental') && variant!=='field' ? 'logs' : 'r16';
  const base = epoch + serial++ * 3600000;
  const n = [192,384,576][rep];
  const rows = Array.from({length:n}, (_, i) => ({
    _time: iso(base + (tied ? Math.floor(i/96) : i)*1000),
    ...(i%3 === 0 ? {_id: 'assigned-' + base + '-' + i} : {}),
    seq: String(i).padStart(6,'0'),
    app: 'a' + i%96,
    label: 'a' + i%96,
    _msg: (i%7===0 ? 'Hello' : 'other') + ' sample ' + i,
  }));
  return { name:[mode,tied?'ties':'unique',direction,rep,variant].join('/'),mode,tied,direction,rep,variant,index,
    start:iso(base),end:iso(base+3599999),endExclusive:iso(base+3600000),rows };
}
function strategy(s) {
  const values = Array.from({length:80}, (_,i)=>'a'+i);
  const list = 'NOT app:in(' + values.map(quote).join(',') + ')';
  const separate = values.map(v=>'NOT app:='+quote(v)).join(' AND ');
  const selector = '{app not_in ('+values.map(quote).join(',')+')}';
  const exclusions = values.map(v=>({term:{app:v}}));
  const terms = [{terms:{app:values}}];
  if(s.variant==='case') return {filters:['_msg:i("Hello")','_msg:"Hello"'],filter:[{match:{_msg:'Hello'}}],must_not:[],matches:r=>r._msg.startsWith('Hello ')};
  if(s.variant==='merge') return {filters:[separate,list],filter:[],must_not:exclusions,matches:r=>Number(r.app.slice(1))>=80};
  if(s.variant==='field') return {filters:[list,'NOT label:in('+values.map(quote).join(',')+')'],filter:[],must_not:[{terms:{label:values}}],matches:r=>Number(r.app.slice(1))>=80};
  if(s.variant==='stream') return {filters:[list,selector],filter:[],must_not:terms,matches:r=>Number(r.app.slice(1))>=80};
  return {filters:['NOT _msg:i("Hello") AND '+separate,selector+' AND NOT _msg:"Hello"'],filter:[],must_not:[{match:{_msg:'Hello'}},...exclusions],
    matches:r=>Number(r.app.slice(1))>=80 && !r._msg.startsWith('Hello ')};
}
async function native(s, query, limit) {
  const params = new URLSearchParams({query,start:s.start,end:s.endExclusive});
  if(limit) params.set('limit',String(limit));
  const t = performance.now();
  const r = await rawRequest(vl,'/select/logsql/query?'+params);
  if(!r.ok) { save('http-error',{case:s.name,query,params:Object.fromEntries(params),status:r.status,text:r.text}); throw Error(r.text); }
  const rows = r.text.trim().split('\n').filter(Boolean).map(JSON.parse);
  save('native',{case:s.name,params:Object.fromEntries(params),ms:performance.now()-t,
    rows:rows.map(r=>r.seq===undefined?r:compact([r])[0])});
  return rows;
}
async function snapshot(s) {
  return native(s,'*');
}
async function insert(s, rows) {
  const t = performance.now();
  const r = await rawRequest(vl,'/insert/jsonline?_stream_fields=app&_time_field=_time',
    {method:'POST',body:ndjson(rows),headers:{'content-type':'application/x-ndjson'}});
  assert.ok(r.ok,r.text);
  save('insert',{case:s.name,first:rows[0].seq,last:rows.at(-1).seq,n:rows.length,ms:performance.now()-t});
  return performance.now();
}
async function visible(s, ack) {
  let rows;
  do {
    rows=await snapshot(s);
    if(rows.length===s.rows.length && new Set(rows.map(r=>r.seq)).size===s.rows.length) {
      assert.deepEqual(rows.map(r=>r.seq).sort(),s.rows.map(r=>r.seq).sort());
      const ms=performance.now()-ack;
      save('visibility',{case:s.name,ms,rows:rows.length,rawIdentitySample:rows.slice(0,8)});
      return ms;
    }
    await delay(50);
  } while(performance.now()-ack<25000);
  throw Error('visibility timeout: '+s.name);
}
function compare(s, st, lane, before, after, actual, expected, page, detail={}) {
  const stable=before!==null && same(bySeq(before),bySeq(after));
  const equal=same(actual,expected);
  let result=equal?'match':stable?'mismatch':'visibility-dependent';
  if(before===null) result=equal?'match':'unbracketed';
  const first=Array.isArray(actual) && Array.isArray(expected) ? Array.from({length:Math.max(actual.length,expected.length)},(_,i)=>i).find(i=>!same(actual[i],expected[i])) : undefined;
  save('comparison',{case:s.name,lane,page,stable,result,first,actual,expected,...detail});
  return result;
}
function adapterOrdered(s, rows) {
  const sign=s.direction==='asc'?1:-1;
  return rows.map(r=>({seq:r.seq,id:identity(r),sort:[Date.parse(r._time),docKey(s.index,identity(r))]}))
    .sort((a,b)=>sign*(a.sort[0]-b.sort[0] || a.sort[1]-b.sort[1]) || a.id.localeCompare(b.id));
}
function directOrdered(s,rows) {
  return compact(rows).sort((a,b)=>(s.direction==='asc'?1:-1)*(Date.parse(a.time)-Date.parse(b.time)||a.seq.localeCompare(b.seq)));
}
async function search(s,st,size,after,full=false) {
  const body={size,track_total_hits:true,query:{bool:{filter:[
    {range:{'@timestamp':{gte:s.start,lte:s.end}}},...st.filter],must_not:st.must_not}},
    sort:[{'@timestamp':{order:s.direction}},{_doc:s.direction}],...(after?{search_after:after}:{})};
  if(!full) body.aggs={timeline:{date_histogram:{field:'@timestamp',fixed_interval:'10s',min_doc_count:1}}};
  const r=await rawRequest(adapter,'/'+s.index+'/_search',{method:'POST',body});
  const traces=await trafficRequests(traffic,'candidate');
  const calls=traces.slice(traceOffset);
  traceOffset=traces.length;
  if(!r.ok){save('http-error',{case:s.name,body,calls,status:r.status,text:r.text}); throw Error(r.text)}
  const data=JSON.parse(r.text);
  const hits=data.hits.hits.map(h=>({seq:h._source.seq,id:h._id,sort:h.sort}));
  const result={hits,total:data.hits.total,buckets:data.aggregations?.timeline.buckets.map(b=>[b.key,b.doc_count])};
  save('adapter',{case:s.name,body,calls,result});
  return result;
}
async function adapterWalk(s,st,initialBefore,fullWalk) {
  let before=initialBefore, after, cursor, seen=[], results=[];
  const walkBefore=initialBefore;
  for(let page=0;page<=Math.ceil(s.rows.length/pageSize);page++){
    if(page>0) before=await snapshot(s);
    const actual=await search(s,st,pageSize,cursor);
    after=await snapshot(s);
    const matches=after.filter(st.matches);
    const ordered=adapterOrdered(s,matches);
    const expected=ordered.filter(r=>!cursor || (s.direction==='asc'?1:-1)*(r.sort[0]-cursor[0]||r.sort[1]-cursor[1])>0).slice(0,pageSize);
    results.push(compare(s,st,'adapter',before,after,actual.hits,expected,page,{cursor}));
    results.push(compare(s,st,'adapter-total',before,after,actual.total,{value:matches.length,relation:'eq'},page));
    results.push(compare(s,st,'adapter-histogram',before,after,actual.buckets,bucket(matches),page));
    seen.push(...actual.hits);
    if(!actual.hits.length) break;
    cursor=actual.hits.at(-1).sort;
    if(!fullWalk && page>=2) break;
  }
  if(fullWalk){
    const pre=await snapshot(s);
    const full=await search(s,st,s.rows.length+1,undefined,true);
    const post=await snapshot(s);
    const expected=adapterOrdered(s,post.filter(st.matches));
    results.push(compare(s,st,'adapter-full',pre,post,full.hits,expected,'full'));
    results.push(compare(s,st,'adapter-walk',walkBefore,post,seen,expected,'walk',{duplicates:seen.length-new Set(seen.map(h=>h.id)).size}));
  }
  return results;
}
async function nativeWalk(s,st,initialBefore,fullWalk) {
  let before=initialBefore, after, results=[];
  for(const [k,filter] of st.filters.entries()){
    let seen=[];
    const walkBefore=k===0?initialBefore:await snapshot(s);
    for(let page=0;page<=Math.ceil(s.rows.length/pageSize);page++){
      if(k||page) before=await snapshot(s);
      // Native tie ordering is explicitly by unique synthetic seq. The adapter uses its own _doc contract.
      const offset=page*pageSize;
      const actual=await native(s,filter+' | sort by (_time '+s.direction+', seq '+s.direction+')'+(offset?' offset '+offset:'')+' limit '+pageSize);
      after=await snapshot(s);
      const expected=directOrdered(s,after.filter(st.matches)).slice(offset,offset+pageSize);
      results.push(compare(s,st,'native-'+k,before,after,compact(actual),expected,page,{offset}));
      seen.push(...compact(actual));
      if(!actual.length || !fullWalk && page>=2) break;
    }
    const pre=await snapshot(s);
    const full=await native(s,filter);
    const count=await native(s,filter+' | stats count() as count');
    const hist=await native(s,filter+' | stats by (_time:10s) count() as count');
    const post=await snapshot(s);
    const matches=post.filter(st.matches);
    results.push(compare(s,st,'native-full-'+k,pre,post,bySeq(full),bySeq(matches),'full'));
    results.push(compare(s,st,'native-total-'+k,pre,post,Number(count[0]?.count??0),matches.length,'full'));
    results.push(compare(s,st,'native-histogram-'+k,pre,post,hist.map(r=>[Date.parse(r._time),Number(r.count)]).sort((a,b)=>a[0]-b[0]),bucket(matches),'full'));
    if(fullWalk) results.push(compare(s,st,'native-walk-'+k,walkBefore,post,seen,directOrdered(s,matches),'walk'));
  }
  return results;
}
async function scenario(s){
  const st=strategy(s);
  save('scenario',{case:s.name,...s,rows:undefined,expected:s.rows.filter(st.matches).map(r=>r.seq),n:s.rows.length});
  const pre=await snapshot(s);
  assert.equal(pre.length,0);
  let ack, writer;
  if(s.mode==='B-active') {
    ack=await insert(s,s.rows.slice(0,96));
    const deadline=performance.now()+25000;
    while((await snapshot(s)).length!==96){assert.ok(performance.now()<deadline);await delay(50);}
    let writing=true;
    writer=(async()=>{try{for(let i=96;i<s.rows.length;i+=24){await delay(350);ack=await insert(s,s.rows.slice(i,i+24));}}finally{writing=false;}})();
    const results=[];
    let cycle=0;
    try {
      do {
        results.push(...await adapterWalk(s,st,await snapshot(s),true));
        results.push(...await nativeWalk(s,st,await snapshot(s),true));
        cycle++;
        await delay(150);
      } while(writing || cycle<3);
    } finally {await writer;}
    const visibilityMs=await visible(s,ack);
    const record={case:s.name,n:s.rows.length,cycles:cycle,visibilityMs,results:Object.fromEntries([...new Set(results)].map(v=>[v,results.filter(x=>x===v).length]))};
    summary.push(record);save('summary',record);console.log(JSON.stringify(record));return;
  }
  if(s.mode==='B'){
    ack=await insert(s,s.rows.slice(0,48));
    writer=(async()=>{for(let i=48;i<s.rows.length;i+=48){await delay(15);ack=await insert(s,s.rows.slice(i,i+48));}})();
  } else ack=await insert(s,s.rows);
  let visibilityMs;
  if(s.mode==='C') visibilityMs=await visible(s,ack);
  if(s.mode==='A-followup') {
    const first=s.rep%2===0?adapterWalk:nativeWalk, second=s.rep%2===0?nativeWalk:adapterWalk;
    const results=[...await first(s,st,null,false),...await second(s,st,await snapshot(s),false)];
    visibilityMs=await visible(s,ack);
    results.push(...await adapterWalk(s,st,await snapshot(s),true));
    results.push(...await nativeWalk(s,st,await snapshot(s),true));
    const record={case:s.name,n:s.rows.length,visibilityMs,results:Object.fromEntries([...new Set(results)].map(v=>[v,results.filter(x=>x===v).length]))};
    summary.push(record);save('summary',record);console.log(JSON.stringify(record));return;
  }
  const fullWalk=s.mode==='C';
  let results=[];
  try {
    const first=s.rep%2===0?adapterWalk:nativeWalk, second=s.rep%2===0?nativeWalk:adapterWalk;
    results.push(...await first(s,st,s.mode==='A'?null:await snapshot(s),fullWalk));
    results.push(...await second(s,st,await snapshot(s),fullWalk));
  } finally { if(writer) await writer; }
  if(s.mode!=='C') visibilityMs=await visible(s,ack);
  const record={case:s.name,n:s.rows.length,visibilityMs,results:Object.fromEntries([...new Set(results)].map(v=>[v,results.filter(x=>x===v).length]))};
  summary.push(record);save('summary',record);console.log(JSON.stringify(record));
}

try{
  await waitUntil('services',30000,async()=>{assert.ok((await rawRequest(adapter,'/')).ok); await trafficRequests(traffic);});
  await defineLogMappings(adapter,{index:'r16',baseFieldTypes:{'@timestamp':'date',seq:'keyword',app:'keyword',label:'keyword',_msg:'text'}});
  traceOffset=(await trafficRequests(traffic)).length;
  if(process.argv.includes('--supplemental')) {
    for(let rep=0;rep<3;rep++) for(const tied of [false,true]) for(const dir of ['asc','desc']) {
      await scenario(fixture('B-active',tied,dir,rep,rep===1?'stream':'combined'));
      await scenario(fixture('C',tied,dir,rep,'field'));
      await scenario(fixture('C',tied,dir,rep,'stream'));
      await scenario(fixture('A-followup',tied,dir,rep,'stream'));
    }
  } else {
    for(let rep=0;rep<3;rep++) for(const mode of ['A','B','C']) for(const tied of [false,true]) for(const dir of ['asc','desc'])
      for(const variant of ['case','merge','stream','combined']) await scenario(fixture(mode,tied,dir,rep,variant));
  }
  save('finished',{summary});
}catch(error){save('fatal',{error:error.stack,summary});throw error;}
console.log(output);
