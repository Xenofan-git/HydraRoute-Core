const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../../internal/ui/static/app.js'), 'utf8');
const start = source.indexOf('async function geoInstallFromForm(');
const end = source.indexOf('\nfunction redrawGeoCatalog(', start);
assert.ok(start >= 0 && end > start);

function fixture({failKind, unavailable = false, initialStatus = {extra_install_ready:true}, pending = false, preflightStatus = {extra_install_ready:true}} = {}) {
 const calls = [], states = [], status = {textContent:'',parentElement:{querySelector:()=>null}}, button = {disabled:false};
 const elements = {};
 for (const k of ['geoip', 'geosite']) {
  elements[k+'_url'] = {value:'https://example.test/'+k+'.dat'};
  elements[k+'_sha256'] = {value:'a'.repeat(64)};
 }
 const form = {elements,querySelector:s=>s==='[data-load-status]'?status:button};
 const context = vm.createContext({
  form, state:{geodata:initialStatus}, geoStatusPending:pending, refreshDashboardGeoStatus:async()=>{calls.push(['preflight']);context.state.geodata=preflightStatus;},
  geoInstallBusy:false, geoDownloadSaved:{mode:"direct",profile_id:""}, geoNetworkDownloadReady:()=>true, geoSourceKey:n=>n, geoType:k=>k==='geoip'?'GeoIP':'GeoSite',
  geoLoadProgress:()=>({show:(percent,label)=>states.push({percent,label}),hide:()=>states.push({hidden:true})}),
  toast:m=>assert.fail(m),
  api:async (path,method,body)=>{
   calls.push(['install',body.kind]);
   if(body.kind===failKind)throw Error('fixture rejected');
  },
  dashboardGeoStatus:async()=>{
   calls.push(['status']);
   return {ready:!unavailable,extra_install_ready:!unavailable,status_unavailable:unavailable};
  },
  redrawGeoCatalog:()=>calls.push(['redraw'])
 });
 vm.runInContext(source.slice(start,end),context);
 return {calls,states,status,button,context,run:()=>vm.runInContext("geoInstallFromForm(form,'test',['geoip','geosite'])",context)};
}
test('two accepted databases use exactly one status read', async()=>{
 const f=fixture();await f.run();
 assert.deepEqual(f.calls,[['install','geoip'],['install','geosite'],['status'],['redraw']]);
 assert.match(f.status.textContent,/GeoIP — установлен · GeoSite — установлен · Готово/);
 assert.equal(f.button.disabled,false);
 assert.equal(f.context.geoInstallBusy,false);
});
test('status read failure does not misreport accepted installations', async()=>{
 const f=fixture({unavailable:true});await f.run();
 assert.match(f.status.textContent,/GeoIP — установлен · GeoSite — установлен · Готово/);
 assert.match(f.status.textContent,/Состояние не подтверждено/);
 assert.doesNotMatch(f.status.textContent,/Ошибка:/);
 assert.equal(f.button.disabled,false);
 assert.equal(f.context.state.geodata.extra_install_ready,false);
});
test('partial success refreshes status and preserves the actual installation error', async()=>{
 const f=fixture({failKind:'geosite'});await f.run();
 assert.deepEqual(f.calls,[['install','geoip'],['install','geosite'],['status'],['redraw']]);
 assert.match(f.status.textContent,/GeoIP — установлен · Ошибка: fixture rejected/);
 assert.doesNotMatch(f.status.textContent,/GeoSite — установлен|Готово/);
 assert.equal(f.states.at(-1).hidden,true);
 assert.equal(f.button.disabled,false);
});
test('first installation failure skips unnecessary status read', async()=>{
 const f=fixture({failKind:'geoip'});await f.run();
 assert.deepEqual(f.calls,[['install','geoip']]);
 assert.match(f.status.textContent,/Ошибка: fixture rejected/);
 assert.equal(f.button.disabled,false);
 assert.equal(f.context.geoInstallBusy,false);
});
test('pending dashboard status is awaited before sending a file request', async()=>{
 const f=fixture({initialStatus:undefined,pending:true});await f.run();
 assert.deepEqual(f.calls,[['preflight'],['install','geoip'],['install','geosite'],['status'],['redraw']]);
 assert.equal(f.button.disabled,false);
});
test('unavailable readiness fails closed with a distinct message', async()=>{
 const f=fixture({initialStatus:{status_unavailable:true},preflightStatus:{status_unavailable:true}});await f.run();
 assert.deepEqual(f.calls,[['preflight']]);
 assert.match(f.status.textContent,/Не удалось проверить готовность/);
 assert.equal(f.button.disabled,false);
});
test('confirmed unconfigured storage sends no install request', async()=>{
 const f=fixture({initialStatus:{extra_install_ready:false}});await f.run();
 assert.deepEqual(f.calls,[]);
 assert.match(f.status.textContent,/не настроено/);
 assert.equal(f.button.disabled,false);
});
