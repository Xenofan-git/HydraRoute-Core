const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const {chromium}=require('playwright');
const source=fs.readFileSync('internal/ui/static/app.js','utf8');
const start=source.indexOf('const hydraTProxyUI='),end=source.indexOf('function connectPage(){',start);
assert(start>=0&&end>start);
test('Hydra TProxy second accordion, default off and real request controls',async()=>{
 const connect=source.slice(end,source.indexOf('let domainDiagTarget=',end));
 assert(connect.indexOf("hydraSection('ports'")<connect.indexOf("hydraSection('tproxy'"));
 assert(connect.indexOf("hydraSection('tproxy'")<connect.indexOf("hydraSection('geo'"));
 const browser=await chromium.launch();
 try{
 for(const width of [390,1280]){
  const page=await browser.newPage({viewport:{width,height:900}});
  await page.setContent('<style>'+fs.readFileSync('internal/ui/static/app.css','utf8')+'</style><div id="hydraTProxyBox"></div>');
  await page.evaluate(()=>{
   window.$=id=>document.getElementById(id);
   window.esc=v=>String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
   window.toast=()=>{};
   window.calls=[];window.available=false;window.block=true;window.active=null;window.recovery=false;
   window.api=async(path,method,payload)=>{
    if(path!='/v1/tproxy')throw Error('wrong endpoint');
    if(method==='PUT'){calls.push(payload);if(!payload.enabled)recovery=false;if(block&&payload.enabled)throw Error('Сначала отключите M-UI TProxy');active=payload.enabled?payload:null}
    return {available:available&&!recovery,recovery_possible:recovery,enabled:!!active,prepared:!!active,config:active,networks:[{interface:'eth0',address:'192.168.1.250',subnet:'192.168.1.0/24',gateway:'192.168.1.1'}],shared_socks:'127.0.0.1:1088',shared_socks_port:1088,error:available?'':'Помощник недоступен'};
   };
  });
  await page.addScriptTag({content:source.slice(start,end)+'\nwindow.loadHydraTProxy=loadHydraTProxy;'});
  await page.evaluate(()=>loadHydraTProxy());
  assert.equal(await page.locator('#hydraTProxyEnabled').isChecked(),false);assert(await page.locator('#hydraTProxyEnabled').isDisabled());
  await page.evaluate(()=>{window.available=true;return loadHydraTProxy();});
  assert.equal(await page.locator('#hydraTProxyEnabled').isChecked(),false);assert(await page.locator('#hydraTProxyEnabled').isDisabled());
  await page.locator('#hydraTProxyInterface').selectOption('eth0|192.168.1.0/24');
  assert.equal(await page.locator('#hydraTProxyGateway').inputValue(),'192.168.1.1');assert(!(await page.locator('#hydraTProxyEnabled').isDisabled()));
  assert.match(await page.locator('#hydraTProxyBox').innerText(),/127.0.0.1:1088/);assert.match(await page.locator('#hydraTProxyBox').innerText(),/192.168.1.250:1088 \(доступ к SOCKS5 из локальной сети не открыт\)/);
  await page.locator('#hydraTProxyEnabled').click();await page.getByRole('alert').filter({hasText:'Сначала отключите M-UI TProxy'}).waitFor();
  assert.equal(await page.locator('#hydraTProxyEnabled').isChecked(),false);
  await page.evaluate(()=>window.block=false);await page.locator('#hydraTProxyEnabled').click();
  await page.getByText('Перехват активен',{exact:true}).waitFor();assert(await page.locator('#hydraTProxyEnabled').isChecked());
  assert(await page.locator('#hydraTProxyInterface').isDisabled());
  assert.deepEqual(await page.evaluate(()=>calls.at(-1)),{enabled:true,interface:'eth0',subnet:'192.168.1.0/24',gateway:'192.168.1.1'});
  await page.locator('#hydraTProxyEnabled').click();await page.getByText('Перехват выключен',{exact:true}).waitFor();
  assert.equal(await page.locator('#hydraTProxyEnabled').isChecked(),false);assert.deepEqual(await page.evaluate(()=>calls.at(-1)),{enabled:false});
  await page.evaluate(()=>{window.recovery=true;return loadHydraTProxy();});
  await page.getByText('Статус перехвата неизвестен',{exact:true}).waitFor();
  await page.locator('#hydraTProxyRecover').click();
  await page.getByText('Перехват выключен',{exact:true}).waitFor();
  assert.deepEqual(await page.evaluate(()=>calls.at(-1)),{enabled:false});
  await page.close();
 }
 }finally{await browser.close()}
});
