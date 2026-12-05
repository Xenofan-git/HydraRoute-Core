
const form=document.getElementById('login'),error=document.getElementById('error'),submit=document.getElementById('submit'),pass=document.getElementById('password');
document.getElementById('toggle').addEventListener('click',()=>{pass.type=pass.type==='password'?'text':'password';document.getElementById('toggle').setAttribute('aria-label',pass.type==='password'?'Показать пароль':'Скрыть пароль')});
form.addEventListener('submit',async e=>{e.preventDefault();error.textContent='';submit.disabled=true;submit.textContent='Проверка…';try{const r=await fetch('/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},credentials:'same-origin',body:JSON.stringify({username:form.username.value,password:pass.value})});const d=await r.json();if(!r.ok)throw new Error(d.error||'Ошибка входа');location.replace('/')}catch(x){error.textContent=x.message||'Не удалось войти';submit.disabled=false;submit.textContent='Войти'}});

try{
 const pending=JSON.parse(sessionStorage.getItem('hrcore-pending-panel-install')||'null');
 if(pending&&/^v[0-9]+[.][0-9]+[.][0-9]+$/.test(pending.tag)&&Number.isFinite(pending.until)&&Date.now()<pending.until){
  const hint=document.createElement('p');hint.className='update-login-hint';hint.setAttribute('role','status');
  hint.textContent='Войдите снова, чтобы проверить результат обновления HydraRoute Core.';
  form.before(hint);
 }
}catch(_){}
