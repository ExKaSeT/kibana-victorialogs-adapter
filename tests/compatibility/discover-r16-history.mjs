// R16 replay of the original 60,000-row/96-stream discover-filter-perf data and filters.
import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { ndjson, rawRequest } from './fixture.mjs';

const vl='http://victorialogs:9428';
const output='/artifacts/r16-history-'+Date.now()+'.jsonl';
const iso=x=>new Date(x).toISOString();
const save=(type,data)=>appendFileSync(output,JSON.stringify({type,at:Date.now(),...data})+'\n');
const same=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const values=Array.from({length:80},(_,i)=>JSON.stringify('a'+i));
const separate=values.map(v=>'NOT app:='+v).join(' AND ');
const list='NOT app:in('+values.join(',')+')';
const selector='{app not_in ('+values.join(',')+')}';
const filters={
  order:['_msg:i("Hello") AND marker:*','marker:* AND _msg:i("Hello")'],
  d:['_msg:i("Hello")','_msg:"Hello"'],
  merge:[separate,list],
  stream:[list,selector],
  combined:['NOT _msg:i("Hello") AND '+separate+' AND marker:*',selector+' AND marker:* AND NOT _msg:"Hello"'],
};
async function run(n,rep){
  const name='history/'+n+'/'+rep+(process.argv.includes('--recheck')?'/recheck':'');
  const base=Date.UTC(2026,2,1+rep);
  const params={start:iso(base),end:iso(base+86400000)};
  const summary=[];
  async function query(filter,limit){
    const req=new URLSearchParams({...params,query:filter,...(limit?{limit:String(limit)}:{})});
    const t=performance.now();
    const response=await rawRequest(vl,'/select/logsql/query?'+req);
    assert.ok(response.ok,response.text);
    const rows=response.text.trim().split('\n').filter(Boolean).map(JSON.parse);
    save('query',{name,params:Object.fromEntries(req),ms:performance.now()-t,data:rows.map(r=>r._time&&r.count===undefined?r._time:r)});
    return rows;
  }
  const count=async()=>Number((await query('* | stats count() as count'))[0]?.count??0);
  const recheck=process.argv.includes('--recheck');
  assert.equal(await count(),recheck?n:0);
  if(!recheck) for(let offset=0;offset<n;offset+=5000){
    const rows=Array.from({length:Math.min(5000,n-offset)},(_,j)=>{
      const i=offset+j;
      return {_time:iso(base+i*1000),app:'a'+i%96,tag:i%11===0?undefined:'yes',marker:i%11===0?'yes':undefined,
        _msg:(i%7===0?'Hello':'other')+' sample '+i+' '+'word '.repeat(24)};
    });
    const t=performance.now();
    const r=await rawRequest(vl,'/insert/jsonline?_stream_fields=app&_time_field=_time',{method:'POST',body:ndjson(rows)});
    assert.ok(r.ok,r.text); save('insert',{name,offset,rows:rows.length,ms:performance.now()-t});
  }
  const ack=performance.now();
  // First request is the historical plain HTTP limit, immediately after last ingest acknowledgement.
  const a=await query(filters.order[rep%2],20);
  const postA=await count();
  const b=await query(filters.order[1-rep%2],20);
  const postB=await count();
  save(recheck?'recheck-first':'fresh',{name,postA,postB,order:[rep%2,1-rep%2],pages:[a.map(r=>r._time),b.map(r=>r._time)],same:same(a.map(r=>r._time),b.map(r=>r._time))});
  let visible=postB;
  while(visible!==n){assert.ok(performance.now()-ack<25000);await delay(25);visible=await count();}
  const visibilityMs=performance.now()-ack;
  for(const [kind,pair] of Object.entries(filters)){
    const expected=Array.from({length:n},(_,i)=>i).filter(i=>{
      if(kind==='order')return i%7===0&&i%11===0;
      if(kind==='d')return i%7===0;
      if(kind==='merge'||kind==='stream')return i%96>=80;
      return i%7!==0&&i%96>=80&&i%11===0;
    }).map(i=>iso(base+i*1000));
    const buckets={};
    for(const ts of expected){const k=Math.floor(Date.parse(ts)/3600000)*3600000;buckets[k]=(buckets[k]??0)+1;}
    const expectedBins=Object.entries(buckets).map(([k,v])=>[Number(k),v]);
    const before=await count();
    for(const k of [rep%2,1-rep%2]){
      const filter=pair[k];
      const full=(await query(filter+' | fields _time')).map(r=>iso(Date.parse(r._time))).sort();
      const page=(await query(filter,20)).map(r=>iso(Date.parse(r._time)));
      const explicit=(await query(filter+' | sort by (_time desc) limit 20')).map(r=>iso(Date.parse(r._time)));
      const total=Number((await query(filter+' | stats count() as count'))[0]?.count??0);
      const hist=(await query(filter+' | stats by (_time:1h) count() as count')).map(r=>[Date.parse(r._time),Number(r.count)]).sort((a,b)=>a[0]-b[0]);
      const after=await count();
      const want=expected.slice(-20).reverse();
      const result={kind,k,stable:before===n&&after===n,full:same(full,expected),page:same(page,want),explicit:same(explicit,want),
        total:total===expected.length,buckets:same(hist,expectedBins),expected:want,actual:page,actualExplicit:explicit,
        first:Array.from({length:Math.max(page.length,want.length)},(_,i)=>i).find(i=>page[i]!==want[i])};
      summary.push(result);save('comparison',{name,...result});
    }
  }
  save('summary',{name,n,visibilityMs,summary});console.log(JSON.stringify({name,visibilityMs,checks:summary.map(({kind,k,full,page,explicit,total,buckets})=>({kind,k,full,page,explicit,total,buckets}))}));
}
try {
  for(const [rep,n] of [5000,24000,60000,60000,60000].entries()) await run(n,rep);
  save('finished',{});
}catch(error){save('fatal',{error:error.stack});throw error;}
console.log(output);
