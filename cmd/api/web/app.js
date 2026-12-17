'use strict';
const $ = s => document.querySelector(s);
const paths = {
  Overview:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
  Services:'M3 4h18v6H3z M3 14h18v6H3z M6 7h1 M6 17h1',
  References:'M2 12h5l3-8 4 16 3-8h5',
  Gate:'M12 2 3 6v6q0 6 9 10 9-4 9-10V6z M8 12l3 3 5-6',
  Approvals:'M4 12l5 5L20 6 M4 6h4 M16 18h4',
  Monitoring:'M3 4h18v13H3z M8 21h8 M12 17v4 M6 11h3l2-4 3 7 2-3h2',
  Audit:'M3 11a9 9 0 1 1 2 7 M3 5v6h6 M12 7v5l3 2',
  Refresh:'M3 11a9 9 0 0 1 16-5l2 3 M21 3v6h-6 M21 13a9 9 0 0 1-16 5l-2-3 M3 21v-6h6',
  ok:'M4 12l5 5L20 6',no:'M6 6l12 12M18 6 6 18'
};
const icon = k => '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="'+paths[k]+'"/></svg>';
const escapeHTML = v => String(v ?? '').replace(/[&<>"']/g,c=>'&#'+c.charCodeAt(0)+';');
const e = escapeHTML;
const date = t => t ? new Date(t).toLocaleString(undefined,{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit'}) : 'No sample';
const tag = (s,c) => '<span class="tag '+e(c||s)+'">'+e(s)+'</span>';
const pages = {Overview:'Overview',Services:'Services',References:'References',Gate:'Gate decision',Approvals:'Approvals',Monitoring:'Monitoring',Audit:'Audit log'};
const link = (key,text) => '<a class="link" href="#'+key+'">'+text+' →</a>';
const notices = $('#notice');
let key='', data, selected='', cursor='', page='Overview', timer, version=0, target, refreshing=false;
let term='', filter='', activeRequest;
const roles = {operator:['notified','acknowledged','migrating','migrated','unknown'],approver:['waived','exempt'],viewer:[]};
const accepted = c => c.status==='migrated'||(['waived','exempt'].includes(c.status)&&c.approver);
const stats = () => {
 const all=data.consumers.length, done=data.consumers.filter(c=>c.status==='migrated').length;
 const cleared=data.consumers.filter(accepted).length;
 const total=data.hourly.reduce((a,b)=>a+b,0);
 const windowHours=data.gate.quiet_window/3.6e12;
 const duration=windowHours%24===0 ? windowHours/24+' days' : windowHours>=1 ? windowHours+' h' : data.gate.quiet_window/1e9+' s';
 const lag=(new Date(data.now)-new Date(data.through))/1000;
 const fresh=!!data.through&&lag>=0&&lag<=60;
 return {all,done,cleared,total,duration,fresh};
};
$('nav').innerHTML=Object.entries(pages).map(([k,v])=>'<a href="#'+k+'">'+icon(k)+v+'</a>').join('');
$('#reload').innerHTML=icon('Refresh');
function route(){
 page=Object.hasOwn(pages,location.hash.slice(1))?location.hash.slice(1):'Overview';
 document.querySelectorAll('nav a').forEach(a=>a.classList.toggle('active',a.hash==='#'+page));
 document.title=pages[page]+' · SchemaSync';
 term=filter='';
 if(data){if(cursor){cursor='';load()}else render()}
}
window.onhashchange=route;
route();
function logOut(){
 activeRequest?.abort();version++;clearInterval(timer);
 key=selected=term=filter=cursor='';data=target=null;refreshing=false;
 $('#edit').close();$('#shell').hidden=true;$('#login').hidden=false;
 $('#view').replaceChildren();$('#change').replaceChildren();$('#identity').replaceChildren();
 $('#toast').hidden=notices.hidden=true;$('#loginError').textContent='';$('#key').value='';$('#key').focus();
}
$('#logout').onclick=$('#out').onclick=logOut;
$('#access').onsubmit=async ev=>{
 ev.preventDefault();key=$('#key').value.trim();$('#key').value='';
 $('#loginError').textContent='';$('#access button').disabled=true;
 await load();$('#access button').disabled=false;
 if(data){timer=setInterval(()=>{if(!document.hidden&&!$('#edit').open&&!cursor&&!refreshing&&!document.activeElement.closest('.filter'))load()},15000)}
};
$('#change').onchange=()=>{selected=$('#change').value;cursor=term=filter='';load()};
$('#reload').onclick=()=>{cursor='';load()};
async function load(){
 const n=++version;
 activeRequest?.abort();activeRequest=new AbortController();
 refreshing=true;$('#reload').disabled=true;$('#sync').textContent='Refreshing';
 const q=new URLSearchParams({change:selected});if(cursor)q.set('before',cursor);
 try{
  const r=await fetch('/dashboard/data?'+q,{headers:{Authorization:'Bearer '+key},signal:activeRequest.signal,cache:'no-store'});
  if(n!==version)return;
  if(r.status===401){logOut();$('#loginError').textContent='Key not recognized. Check your dashboard key.';return}
  if(!r.ok)throw Error();
  const result=await r.json();if(n!==version)return;
  data=result;
  for(const k of ['history','consumers','changes','recent'])data[k]??=[];
  selected=data.change.id||'';
  $('#change').innerHTML=data.changes.slice().reverse().map(c=>'<option value="'+e(c.id)+'">'+e(c.id)+' · '+e(c.new_target)+'</option>').join('')||'<option>No changes</option>';
  if(selected)$('#change').value=selected;
  $('#identity').innerHTML=e(data.name)+'<small>'+e(data.role)+'</small>';
  $('#login').hidden=true;$('#shell').hidden=false;notices.hidden=true;
  $('#sync').className='';$('#sync').textContent=cursor?'History paused':'Updated '+new Date().toLocaleTimeString();
  render();
 }catch(err){
  if(n!==version)return;
  if(!data){key='';$('#loginError').textContent='Registry unavailable. Check the connection and permissions.'}
  else{
   $('#change').value=selected=data.change.id||'';
   $('#sync').className='warn';$('#sync').textContent='Disconnected';
   notices.textContent='Refresh failed. The gate decision is unavailable until the registry reconnects.';notices.hidden=false;
   $('#view').replaceChildren();
  }
 }finally{if(n===version){refreshing=false;$('#reload').disabled=false}}
}
const card=(title,value,note,k,i)=>'<section class="panel card c'+i+'"><div class="row">'+e(title)+'<span class="badgeIcon">'+icon(k)+'</span></div><strong>'+e(value)+'</strong><small>'+e(note)+'</small></section>';
const head=(title,extra='',note='')=>'<div class="sectionHead"><div><h2>'+e(title)+'</h2>'+(note?'<small>'+e(note)+'</small>':'')+'</div>'+extra+'</div>';
function table(labels,rows,empty){
 if(!rows.length)return '<div class="empty">'+e(empty)+'</div>';
 return '<div class="scroll"><table><thead><tr>'+labels.map(s=>'<th>'+e(s)+'</th>').join('')+'</tr></thead><tbody>'+rows.map(row=>'<tr>'+row.map(cell=>'<td>'+cell+'</td>').join('')+'</tr>').join('')+'</tbody></table></div>';
}
function chart(){
 const a=data.hourly, max=Math.max(...a,1);
 const bars=a.map((v,i)=>{
  const tip=e((24-i)+'–'+(23-i)+'h ago · '+v);
  return '<div class="bar" tabindex="0" aria-label="'+tip+'" data-tip="'+tip+'"><i style="height:'+100*v/max+'%"></i></div>'
 }).join('');
 return '<section class="panel">'+head('Reference activity',page==='Overview'?link('References','View all'):'','Last 24 hours · '+stats().total+' observed references')+'<div class="chart"><div class="plot">'+bars+'</div><div class="axis"><span>24h ago</span><span>18h</span><span>12h</span><span>6h</span><span>Now</span></div></div></section>';
}
function gatePanel(){
 const s=stats(),g=data.gate;
 const check=(yes,label)=>'<div class="row"><span class="'+(yes?'ok':'no')+'">'+icon(yes?'ok':'no')+'</span>'+e(label)+'</div>';
 const activity=!g.reasons?.some(r=>r.includes('access'));
 return '<section class="panel">'+head('Gate decision',tag(g.pass?'Pass':'Blocked',g.pass?'good':'bad'))+'<div class="gate">'+
 check(s.all>0&&s.all===s.cleared,s.all?s.cleared+' of '+s.all+' consumers cleared':'No consumers registered')+
 check(data.covered,s.duration+' of coverage '+(data.covered?'verified':'required'))+
 check(s.all&&activity,!s.all?'Register a consumer to evaluate':activity?'No blocking access observed':'Blocking access observed')+
 (page==='Overview'?link('Gate','Review decision'):'<small>Evaluated '+e(date(g.evaluated_at))+'</small>')+'</div></section>';
}
function services(short=false){
 const approvals=page==='Approvals';
 const disabled=data.role==='viewer';
 const list=data.consumers.map((c,i)=>({...c,index:i})).filter(c=>(!term||[c.consumer_name,c.owner,c.repo].join(' ').toLowerCase().includes(term.toLowerCase()))&&(!filter||c.status===filter));
 const rows=(short?list.slice(0,5):list).map(c=>[
 e(c.consumer_name)+(c.repo?'<small>'+e(c.repo)+'</small>':''),e(c.owner),tag(c.status),e(c.approver||'—'),
 ...(short?[e(date(c.updated_at))]:disabled?[e(date(c.updated_at))]:['<button data-edit="'+c.index+'">'+(data.role==='approver'?'Review':'Update')+'</button>'])
 ]);
 return table(['Service','Owner','Status','Approved by',short||disabled?'Updated':'Action'],rows,term||filter?'No matching services.':'No consumers registered for this change.');
}
function registry(){
 const statuses=[...new Set(data.consumers.map(c=>c.status))].sort();
 const tools='<div class="filter"><input type="search" id="find" aria-label="Search services" placeholder="Search service or owner" value="'+e(term)+'"><select id="filter" aria-label="Filter status"><option value="">All statuses</option>'+statuses.map(s=>'<option '+(filter===s?'selected':'')+'>'+e(s)+'</option>').join('')+'</select></div>';
 const note=page==='Approvals'?({viewer:'Read-only access. Sign in as an approver to grant exceptions.',operator:'Operators can return a consumer to a pending state for review.',approver:'Review each service before granting a waiver or exemption.'}[data.role]):'Consumer registrations for the selected change';
 return '<section class="panel">'+head(page==='Approvals'?'Exception review':'Registered services',tools,note)+'<div id="results">'+services()+'</div></section>';
}
function monitoring(){
 const s=stats();
 return '<div class="stack"><div class="cards">'+card('Registry','Online','Snapshot loaded','Services',0)+card('Telemetry',s.fresh?'Fresh':'Stale','60-second freshness limit','Monitoring',1)+card('Quiet window',s.duration,'Server minimum','Audit',2)+card('Coverage',data.covered?'Complete':'Missing','Continuous monitoring','Gate',3)+'</div><section class="panel">'+head('Asset health',tag(s.fresh?'Current':'Needs attention',s.fresh?'good':'warn'))+table(['Asset','Latest checkpoint','Coverage'],[['<code>'+e(data.change.asset_urn)+'</code>',e(date(data.through)),e(data.covered?'Verified':'Incomplete or stale')]])+'</section>'+chart()+'</div>';
}
function content(){
 const s=stats();
 switch(page){
 case 'Overview':return '<div class="cards">'+card('Services',s.all,'Registered consumers','Services',0)+card('Migrated',s.all?Math.round(s.done/s.all*100)+'%':'—',s.done+' of '+s.all+' services','Approvals',1)+card('References',s.total,'Last 24 hours','References',2)+card('Exceptions',s.cleared-s.done,'Waived or exempt','Gate',3)+'</div><div class="split">'+chart()+gatePanel()+'</div><section class="panel">'+head('Registered services',link('Services','All services'))+services(true)+'</section>';
 case 'Services':case 'Approvals':return registry();
 case 'Monitoring':return monitoring();
 case 'Gate':return '<div class="stack">'+gatePanel()+'<section class="panel">'+head(data.gate.pass?'All checks passed':'Blocking conditions')+(data.gate.reasons?.length?'<ul class="reasons">'+data.gate.reasons.map(s=>'<li>'+e(s)+'</li>').join('')+'</ul>':'')+'</section></div>';
 case 'References':return '<div class="stack">'+chart()+'<section class="panel">'+head('Recent references','','Latest 50 observations for this asset')+table(['Time','Consumer','Source'],data.recent.map(r=>[e(date(r.seen_at)),e(r.consumer||'Unattributed'),'<code>'+e(r.source)+'</code>']),'No access recorded.')+'</section></div>';
 case 'Audit':return '<section class="panel">'+head('Change history',cursor?'<button id="latest">Latest</button>':'','Newest first · 50 records per page')+table(['Time','Actor','Action','Before','After'],data.history.map(r=>[e(date(r.created_at)),e(r.actor||'—'),e(r.action),e(r.before||'—'),e(r.after||'—')]),'No more audit entries.')+(data.history.length===50?'<div class="pad"><button id="older">Older entries →</button></div>':'')+'</section>';
 }
}
function render(){
 const c=data.change;
 if(!selected){$('#view').innerHTML='<div class="panel empty"><h2>No changes registered</h2><p>Create a change with the ss CLI to start tracking services.</p></div>';return}
 $('#view').innerHTML='<div class="title"><div><h1>'+e(page==='Overview'?'Migration overview':pages[page])+'</h1><p class="muted"><code>'+e(c.asset_urn)+'</code> · '+e(c.old_target||'Original')+' → '+e(c.new_target)+'</p></div>'+tag(c.phase,'blue')+'</div>'+content();
 if($('#find')){
  $('#find').oninput=ev=>{term=ev.target.value;$('#results').innerHTML=services()};
  $('#filter').onchange=ev=>{filter=ev.target.value;$('#results').innerHTML=services()};
 }
 if($('#older'))$('#older').onclick=()=>{cursor=data.history.at(-1).id;load()};
 if($('#latest'))$('#latest').onclick=()=>{cursor='';load()};
}
$('#view').onclick=ev=>{
 const b=ev.target.closest('[data-edit]');if(!b||refreshing)return;
 const c=data.consumers[b.dataset.edit];
 target={change:selected,consumer:c.consumer_name};
 $('#permission').textContent=data.role+' review';
 $('#serviceName').textContent=c.consumer_name;
 $('#current').textContent='Current status: '+c.status+' · '+selected;
 $('#status').innerHTML='<option value="">Choose a status</option>'+roles[data.role].filter(s=>s!==c.status).map(s=>'<option>'+e(s)+'</option>').join('');
 $('#explain').textContent=data.role==='approver'?'This exception allows the consumer to skip migration. Your database identity will be recorded.':'This updates migration progress and replaces any prior exception. Your database identity will be recorded.';
 $('#submitError').textContent='';$('#edit').showModal();
};
$('#cancel').onclick=()=>$('#edit').close();
$('#transition').onsubmit=async ev=>{
 ev.preventDefault();
 const btn=$('#transition .primary');btn.disabled=true;
 try{
 const response=await fetch('/dashboard/status',{method:'POST',headers:{Authorization:'Bearer '+key,'Content-Type':'application/json'},body:JSON.stringify({...target,status:$('#status').value})});
 if(!response.ok)throw Error(response.status===403?'Your database role cannot make this change.':'Unable to confirm. Refresh the registry before retrying.');
 $('#edit').close();$('#toast').textContent='Status updated · Audit entry recorded';$('#toast').hidden=false;setTimeout(()=>$('#toast').hidden=true,3500);
 filter='';await load();
 }catch(err){$('#submitError').textContent=err.message}finally{btn.disabled=false}
};
