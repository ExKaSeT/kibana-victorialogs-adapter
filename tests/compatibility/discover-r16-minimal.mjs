// R16 reproducer: observe projected time visibility, raw rows and stream index separately.
import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { createHash } from 'node:crypto';
import { ndjson, rawRequest } from './fixture.mjs';
import { trafficRequests } from './vl-traffic.mjs';

const vl='http://victorialogs:9428', adapter='http://adapter:9200', traffic='http://vl-traffic:8080';
const output='/artifacts/r16-minimal-'+Date.now()+'.jsonl';
const iso=x=>new Date(x).toISOString();
const times=rows=>rows.map(r=>iso(Date.parse(r._time)));
const same=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const save=(type,data)=>appendFileSync(output,JSON.stringify({type,at:Date.now(),...data})+'\n');
const id=r=>r._id||createHash('sha256').update(Object.keys(r).sort().map(k=>k+':'+r[k]+'|').join('')).digest('hex').slice(0,16);
let traceOffset=(await trafficRequests(traffic)).length;
const filter='_msg:i("Hello") AND marker:*';
const nativeD='marker:* AND _msg:"Hello"';
const values=Array.from({length:80},(_,i)=>JSON.stringify('a'+i));
const selector='{app not_in ('+values.join(',')+')}';
const rowList='NOT app:in('+values.join(',')+')';

async function run(n,rep){
  const name='minimal/'+n+'/'+rep;
  const pairRepeat=process.argv.includes('--pair-repeat');
  const base=Date.UTC(2026,3,(pairRepeat?23:process.argv.includes('--small-repeat')?15:1)+rep);
  const params={start:iso(base),end:iso(base+86400000)};
  const expected=Array.from({length:n},(_,i)=>i).filter(i=>i%7===0&&i%11===0).map(i=>iso(base+i*1000));
  const want=expected.slice(-20).reverse();
  const streamCount=Array.from({length:n},(_,i)=>i).filter(i=>i%96>=80).length;
  let ack;
  async function q(query,limit,detail=false){
    const req=new URLSearchParams({...params,query,...(limit?{limit:String(limit)}:{})});
    const t=performance.now(),r=await rawRequest(vl,'/select/logsql/query?'+req);
    assert.ok(r.ok,r.text);
    const rows=r.text.trim().split('\n').filter(Boolean).map(JSON.parse);
    save('query',{name,params:Object.fromEntries(req),ms:performance.now()-t,afterAck:ack===undefined?null:t-ack,
      data:detail?rows:rows.map(r=>r._time?{time:r._time,...(r._msg?{id:id(r)}:{})}:r)});
    return rows;
  }
  async function es(){
    const body={size:20,track_total_hits:true,sort:[{'@timestamp':'desc'},{_doc:'desc'}],
      query:{bool:{filter:[{range:{'@timestamp':{gte:params.start,lte:iso(base+86399999)}}},
        {match:{_msg:'Hello'}},{exists:{field:'marker'}}]}},
      aggs:{timeline:{date_histogram:{field:'@timestamp',fixed_interval:'1h',min_doc_count:1}}}};
    const t=performance.now(),r=await rawRequest(adapter,'/logs/_search',{method:'POST',body});
    const calls=(await trafficRequests(traffic)).slice(traceOffset);traceOffset+=calls.length;
    assert.ok(r.ok,r.text);
    const data=JSON.parse(r.text), hits=data.hits.hits.map(h=>({id:h._id,sort:h.sort,time:iso(Date.parse(h._source['@timestamp']))}));
    save('adapter',{name,body,calls,afterAck:t-ack,hits,total:data.hits.total,buckets:data.aggregations.timeline.buckets});
    return {hits,total:data.hits.total.value,buckets:data.aggregations.timeline.buckets};
  }
  assert.equal(Number((await q('* | stats count() as count'))[0]?.count??0),0);
  for(let offset=0;offset<n;offset+=5000){
    const rows=Array.from({length:Math.min(5000,n-offset)},(_,j)=>{
      const i=offset+j;
      return {_time:iso(base+i*1000),app:'a'+i%96,tag:i%11===0?undefined:'yes',marker:i%11===0?'yes':undefined,
        _msg:(i%7===0?'Hello':'other')+' sample '+i+' '+'word '.repeat(24)};
    });
    const r=await rawRequest(vl,'/insert/jsonline?_stream_fields=app&_time_field=_time',{method:'POST',body:ndjson(rows)});
    assert.ok(r.ok,r.text);save('insert',{name,offset,rows:rows.length});
  }
  ack=performance.now();
  // No pre-read or wait after the last insert.
  const immediate=await q(filter,20,true);
  save('immediate',{name,actual:times(immediate),expected:want});
  let first={}, rounds=0, mismatch=0, esMismatch=0, evidence=[], converged=false;
  do{
    const before=times(await q(filter+' | fields _time')).sort();
    const dBefore=pairRepeat?times(await q(nativeD+' | fields _time')).sort():null;
    const raw=await q(filter,20,true);
    const exp=await q(filter+' | sort by (_time desc) limit 20',undefined,true);
    const projection=await q(filter+' | fields _time | sort by (_time desc) limit 20');
    const withApp=await q(filter+' | fields _time,app | sort by (_time desc) limit 20',undefined,true);
    const withStream=await q(filter+' | fields _time,_stream | sort by (_time desc) limit 20',undefined,true);
    const allRaw=await q(filter);
    const d=await q(nativeD,20,true);
    const esResult=await es();
    const rowsCount=Number((await q('* | stats count() as count'))[0]?.count??0);
    const sc=Number((await q(selector+' | stats count() as count'))[0]?.count??0);
    const lc=Number((await q(rowList+' | stats count() as count'))[0]?.count??0);
    const after=times(await q(filter+' | fields _time')).sort();
    const dAfter=pairRepeat?times(await q(nativeD+' | fields _time')).sort():null;
    const test={...(pairRepeat?{dProjectedFull:same(dBefore,expected)&&same(dAfter,expected)}:{}),projectedFull:same(before,expected)&&same(after,expected),rawPage:same(times(raw),want),explicit:same(times(exp),want),
      projectedPage:same(times(projection),want),appProjection:same(times(withApp),want),streamProjection:same(times(withStream),want),
      rawFull:same(times(allRaw).sort(),expected),dPage:same(times(d),want),adapterPage:same(esResult.hits.map(h=>h.time),want),
      adapterTotal:esResult.total===expected.length,allCount:rowsCount===n,streamCount:sc===streamCount,rowListCount:lc===streamCount};
    const elapsed=performance.now()-ack;
    for(const [k,v] of Object.entries(test))if(v&&first[k]===undefined)first[k]=elapsed;
    if(test.projectedFull&&!test.rawPage)mismatch++;
    if(test.projectedFull&&!test.adapterPage)esMismatch++;
    const record={name,round:rounds++,elapsed,beforeCount:before.length,afterCount:after.length,rawCount:raw.length,rawFullCount:allRaw.length,
      rowsCount,sc,lc,adapterTotal:esResult.total,firstExpected:want[0],firstRaw:times(raw)[0],firstAdapter:esResult.hits[0],test};
    if(evidence.length<3||test.projectedFull&&!test.rawPage)evidence.push(record);
    save('round',record);
    if(Object.values(test).every(Boolean)){converged=true;break;}
    await delay(50);
  }while(performance.now()-ack<25000);
  const report={name,n,rounds,mismatch,esMismatch,first,evidence,converged};
  save('summary',report);console.log(JSON.stringify(report));
  assert.ok(converged,'visibility did not converge: '+name);
}
try {
  const sizes=process.argv.includes('--pair-repeat')?[30000,30000,30000,60000,60000,60000]:process.argv.includes('--small-repeat')?[24000,24000,30000,30000,30000]:[24000,30000,40000,50000,60000,60000,60000];
  for(const [rep,n] of sizes.entries()) await run(n,rep);
  save('finished',{});
}catch(error){save('fatal',{error:error.stack});throw error;}
console.log(output);
