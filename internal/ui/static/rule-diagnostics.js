(function(){
'use strict';
let snapshot='',generation=0,timer=null,report=null,busy=false,error='',request=null,config=null,dialog=null,profileLabel=null;
const endpoint='/v1/routing/diagnostics';
function node(tag,cls,text){
 const el=document.createElement(tag);
 if(cls)el.className=cls;
 if(text!==undefined)el.textContent=text;
 return el;
}
function ruleName(pos){
 const r=config?.rules?.[pos-1];
 return '№ '+pos+(r?.name?' · '+r.name:'');
}
function targetName(pos){
 const r=config?.rules?.[pos-1];
 if(!r)return '—';
 if(r.action==='direct')return 'DIRECT';
 if(r.action==='block')return 'BLOCKED';
 return profileLabel?.(r.profile_id)||r.profile_id||'—';
}
function findings(){return Array.isArray(report?.findings)?report.findings:[];}
function validFinding(f){
 return Number.isInteger(f.earlier_position)&&Number.isInteger(f.later_position)&&f.earlier_position>0&&f.earlier_position<f.later_position&&f.later_position<=(config?.rules?.length||0)&&config.rules[f.earlier_position-1]?.id===f.earlier_id&&config.rules[f.later_position-1]?.id===f.later_id;
}
function currentFindings(){return findings().filter(validFinding);}
function summary(){
 if(busy)return 'Проверяем…';
 if(error)return 'Ошибка диагностики';
 if(report?.state==='disabled')return 'Общий SOCKS5 выключен';
 if(report?.state==='invalid')return 'Есть некорректные условия';
 const n=currentFindings().length;
 if(!report)return 'Не проверено';
 const incomplete=report.truncated||report.geo_unresolved?.length;return n?'Перекрытия: '+n+(incomplete?' · Проверка неполная':''):incomplete?'Проверка неполная':'Перекрытий не выявлено';
}
function renderDialog(){
 if(!dialog?.isConnected)return;
 const body=dialog.querySelector('.rule-diag-body');
 body.replaceChildren();
 body.append(node('p','rule-diag-status',summary()));
 if(error)body.append(node('p','rule-diag-warning',error));
 if(report){
  const stats=node('div','rule-diag-stats muted-note');
  stats.append(node('p','','Проверено активных условных правил: '+Number(report.checked_rules||0)));
  stats.append(node('p','','Раскрыто геокатегорий: '+Number(report.geo_expanded||0)+' из '+(Number(report.geo_expanded||0)+(report.geo_unresolved||[]).length)));
  body.append(stats);
  if(report.truncated)body.append(node('p','rule-diag-warning','Достигнут лимит анализа. Результат неполный.'));
  if(report.geo_unresolved?.length){
   const labels={busy:'Диагностика занята — повторите проверку',budget:'Лимит анализа',asset_unavailable:'Файл недоступен или не прошёл проверку',missing_or_empty:'Категория отсутствует или пуста',unsupported:'Неподдерживаемое условие',category_invalid:'Ошибка чтения категории',analysis_rejected:'Условие или лимит компилятора',not_processed:'Не обработано'};
   const details=node('details','rule-diag-finding'),head=node('summary','rule-diag-warning','Не проверены по содержимому: '+report.geo_unresolved.length);details.append(head);
   for(const v of report.geo_unresolved)details.append(node('div','rule-diag-pair',v+' — '+(labels[report.geo_reasons?.[v]]||'Причина не определена')));
   body.append(details);
  }
  for(const v of report.invalid_rules||[])body.append(node('p','rule-diag-warning','Некорректное правило: '+v));
  for(const f of currentFindings()){
   const card=node('article','rule-diag-finding');
   card.dataset.later=String(f.later_position);
   card.append(node('strong',f.different_target?'rule-diag-warning':'',f.kind==='shadowed'?'Полное перекрытие':f.kind==='partial_domains'?'Частичное перекрытие доменов':'Перекрытие ветви ИЛИ'));
   card.append(node('div','rule-diag-pair',ruleName(f.earlier_position)+' → '+targetName(f.earlier_position)));
   card.append(node('div','rule-diag-pair',ruleName(f.later_position)+' → '+targetName(f.later_position)));
   card.append(node('p','muted-note',f.kind==='shadowed'?'Условия позднего правила целиком охвачены более ранним.':f.kind==='partial_domains'?'Более раннее правило охватывает '+f.covered_domains+' из '+f.total_domains+' доменных условий позднего правила.':'Более раннее правило охватывает '+f.covered_branches+' из '+f.total_branches+' ветвей.'));
   if(f.examples?.length)card.append(node('p','muted-note','Примеры: '+f.examples.join(', ')));
   card.append(node('p',f.different_target?'rule-diag-warning':'muted-note',f.different_target?'Разные исходящие: проверьте порядок правил.':'Одинаковое исходящее: возможное избыточное правило.'));
   body.append(card);
  }
 }
 body.append(node('p','muted-note','Статическая проверка текущего черновика. Последнее правило по умолчанию не проверяется на перекрытия: оно намеренно обрабатывает всё остальное. Использует доступные локальные GeoSite/GeoIP и пользовательские доменные списки ext:; неподдерживаемые или слишком большие категории проверяются только на точное совпадение названия. Не вычисляет произвольные пересечения регулярных выражений или объединение нескольких ранних правил. Не подтверждает реальную передачу трафика и не изменяет настройки.'));
}
function openDialog(pos){
 if(dialog?.isConnected)dialog.remove();
 dialog=node('dialog','rule-diag-dialog card');
 dialog.id='ruleDiagnosticsDialog';dialog.setAttribute('aria-labelledby','ruleDiagnosticsTitle');
 const header=node('div','section-title'),title=node('h2','','Диагностика правил');
 title.id='ruleDiagnosticsTitle';header.append(title);
 const close=node('button','copy-btn','×');close.type='button';close.setAttribute('aria-label','Закрыть окно диагностики');close.onclick=()=>dialog?.close();header.append(close);
 const body=node('div','rule-diag-body');body.setAttribute('aria-live','polite');
 const actions=node('div','form-actions'),refresh=node('button','button secondary','Проверить снова');refresh.type='button';refresh.onclick=()=>start(true);const dismiss=node('button','button secondary','Закрыть');dismiss.type='button';dismiss.onclick=()=>dialog?.close();actions.append(refresh,dismiss);
 dialog.append(header,body,actions);document.body.append(dialog);
 const opened=dialog;opened.addEventListener('close',()=>{opened.remove();if(dialog===opened)dialog=null;},{once:true});
 renderDialog();dialog.showModal();
 if(pos)dialog.querySelector('[data-later="'+pos+'"]')?.scrollIntoView({block:'nearest'});
}
function paint(){
 const toolbar=document.querySelector('.rules-toolbar');
 if(!toolbar)return;
 let button=document.getElementById('ruleDiagnosticsButton');
 if(!button){
  button=node('button','rules-tool-btn');button.id='ruleDiagnosticsButton';button.type='button';
  toolbar.insertBefore(button,document.getElementById('rulesHelp'));
  button.onclick=()=>openDialog();
 }
 const list=currentFindings();
 button.textContent='Диагностика'+(list.length?' ('+list.length+')':'');
 button.dataset.smartHelp=summary();button.dataset.smartHelpPassive='true';button.classList.toggle('rule-diag-warning',list.some(f=>f.different_target)||!!error);
 for(const row of document.querySelectorAll('.rule-card[data-rule]')){
  row.querySelector('.rule-diag-marker')?.remove();
  const pos=Number(row.dataset.rule)+1;
  const matches=list.filter(f=>f.later_position===pos);
  if(!matches.length)continue;
  const cell=row.querySelector('.rules-comment');if(!cell)continue;
  const marker=node('button','rule-diag-marker'+(matches.some(f=>f.different_target)?' rule-diag-warning':''));
  marker.type='button';marker.textContent='⚠ '+matches.length;marker.dataset.smartHelp='Перекрытие условий: '+matches.length+'. Нажмите для подробностей.';marker.dataset.smartHelpPassive='true';
  marker.setAttribute('aria-label','Диагностика правила '+pos);marker.onclick=()=>openDialog(pos);
  cell.append(marker);
 }
 renderDialog();
}
async function start(force=false){
 if(!config||!request)return;
 clearTimeout(timer);timer=null;
 if(!force&&report)return;
 const seq=++generation,key=snapshot;
 const data=JSON.parse(key);
 report=null;error='';busy=true;paint();
 try{
  const got=await request(endpoint,'POST',data);
  if(seq!==generation||key!==snapshot)return;
  if(!got||!Array.isArray(got.findings)||!['checked','invalid','disabled'].includes(got.state))throw new Error('Некорректный ответ API');
  report=got;
 }catch(err){if(seq===generation&&key===snapshot)error=err.message||String(err);}
 finally{if(seq===generation&&key===snapshot){busy=false;paint();}}
}
function update(cfg,api,label){
 request=api;profileLabel=label;
 if(!cfg){
  clearTimeout(timer);timer=null;generation++;snapshot='';config=null;report=null;busy=false;error='';
  if(dialog?.isConnected)dialog.close();
  return;
 }
 config=cfg;
 // Restrict to analysis inputs and compare every structural mutation.
 const next=JSON.stringify({enabled:!!cfg.enabled,rules:cfg.rules||[]});
 if(next!==snapshot){
  clearTimeout(timer);generation++;snapshot=next;report=null;error='';busy=!!cfg.enabled;
  if(!cfg.enabled)report={state:'disabled',checked_rules:0,findings:[]};
  else timer=setTimeout(()=>start(),180);
 }
 paint();
}
window.HRRuleDiagnostics={update};
})();
