import {registerReminders} from './pending-reminders.js';
import {pendingNotifications} from '../../internal/html/components/pending-notifications.js';
import '../../internal/html/css/pending-notifications.css';
import {apiRequest} from './auth.js';
import {config} from './config.js';
import {responseError} from './game-data.js';
import {registryTable,registryActions,registryAction} from './registry-table.js';

const element=(tag,text)=>{const node=document.createElement(tag);if(text!==undefined)node.textContent=text;return node;};
const levelCurrency=new Intl.NumberFormat('en-US',{style:'currency',currency:'USD'});
const url=path=>new URL(path,config.apiBase).href;
const feeText=value=>{const amount=Number(String(value??'0').replace(/[$,\s]/g,''));return Number.isFinite(amount)&&amount>=0?amount.toFixed(2):'0.00';};
const messageText=response=>typeof response.data==='string'?response.data.trim():response.data?.message||response.data?.error||responseError(response);

export function createSettings(root){
 root.innerHTML=`
  <p id="mobile-settings-message" class="mobile-message" role="status" aria-live="polite"></p>
  <section class="settings-sports" aria-labelledby="active-sports-heading">
   <h3 id="active-sports-heading">Active Sports</h3>
   <div id="mobile-supported-sports" class="settings-sport-choices" role="group" aria-labelledby="active-sports-heading"></div>
   <div class="settings-sport-actions"><button type="button" id="mobile-cancel-sports" class="secondary">Cancel</button><button type="button" id="mobile-save-sports">Save sports</button></div>
  </section>
  <section class="settings-sports" aria-labelledby="notification-heading">
   <h3 id="notification-heading">Pending Game Notifications</h3>
   <p>At 7 AM Eastern, get a summary of pending games in the next 48 hours. After 7 AM, you’ll also get an alert for each pending game added or moved into that same window. Choose Android or Both and save to register this phone for push notifications.</p>
   <div class="pending-notifications"></div>
  </section>
  <section class="settings-levels" aria-labelledby="mobile-levels-heading">
   <div class="settings-level-toolbar"><h3 id="mobile-levels-heading">Levels</h3><button type="button" id="mobile-add-level">Add level</button></div>
   <p>New levels are created inactive and must be activated before selecting them on games.</p>
   <div id="mobile-levels" aria-live="polite"></div>
  </section>
  <dialog id="mobile-level-dialog" class="mobile-dialog settings-level-dialog" aria-labelledby="mobile-level-dialog-title">
   <h3 id="mobile-level-dialog-title">Add level</h3>
   <form id="mobile-level-form" class="mobile-page-form">
    <label>Sport<select name="sport" required><option value="">Select sport</option></select></label>
    <label>Level name<input name="name" maxlength="50" required></label>
    <label>Game fee<input name="gameFee" type="number" min="0" step="0.01" value="0.00" required></label>
    <p id="mobile-level-dialog-message" class="mobile-message wide" role="status"></p>
    <div class="mobile-actions wide"><button type="button" id="mobile-level-cancel" class="secondary">Cancel</button><button type="submit">Save level</button></div>
   </form>
  </dialog>`;

 const notifications=pendingNotifications(root.querySelector('.pending-notifications'),
  payload=>apiRequest(url('/api/mobile/settings/notifications'),payload?'POST':'GET',payload),true,{registerReminders});
 const message=root.querySelector('#mobile-settings-message');
 const supported=root.querySelector('#mobile-supported-sports');
 const levelDialog=root.querySelector('#mobile-level-dialog');
 const levelMessage=root.querySelector('#mobile-level-dialog-message');
 const addLevel=root.querySelector('#mobile-add-level');
 const levelForm=root.querySelector('#mobile-level-form');
 const levelsRoot=root.querySelector('#mobile-levels');
 let editingLevel=null;
 let canWrite=false,busy=false,sports=[],levels=[],savedSupported=new Set(),selectedSupported=new Set();
 const setMessage=(element,text,type='')=>{element.textContent=text;element.className=`mobile-message${type?` mobile-${type}`:''}`;};

 function syncWriteState(){
  const disabled=!canWrite||busy;
  const sportsChanged=savedSupported.size!==selectedSupported.size||[...selectedSupported].some(sport=>!savedSupported.has(sport));
  root.querySelector('#mobile-save-sports').disabled=disabled||!sportsChanged;
  root.querySelector('#mobile-cancel-sports').disabled=disabled||!sportsChanged;
  addLevel.disabled=disabled;
  supported.querySelectorAll('input').forEach(input=>input.disabled=!canWrite||busy);
  levelForm.querySelectorAll('input,select,button').forEach(input=>input.disabled=disabled);
  root.querySelectorAll('.mobile-level-actions button').forEach(button=>button.disabled=disabled);
 }
 function renderSports(){
  supported.replaceChildren();
  for(const sport of sports.filter(item=>item.active&&item.name)){
   const label=document.createElement('label');
   const checkbox=document.createElement('input');checkbox.type='checkbox';checkbox.value=sport.name;checkbox.checked=selectedSupported.has(sport.name);
   checkbox.addEventListener('change',()=>{if(checkbox.checked)selectedSupported.add(sport.name);else selectedSupported.delete(sport.name);syncWriteState();});
   const name=document.createElement('span');name.textContent=sport.name;label.append(checkbox,name);supported.append(label);
  }
  if(!supported.childElementCount){const empty=document.createElement('p');empty.textContent='No active sports are available.';supported.append(empty);}
  syncWriteState();
 }
 function renderLevelSports(selected=''){
  const select=levelForm.elements.namedItem('sport');
  select.replaceChildren(new Option('Select sport',''));
  const options=sports.filter(sport=>sport.name&&(editingLevel||(sport.active&&savedSupported.has(sport.name)))).map(sport=>sport.name);
  for(const name of [...new Set(options)].sort((a,b)=>a.localeCompare(b)))select.add(new Option(name,name));
  if(selected&&!Array.from(select.options).some(option=>option.value===selected))select.add(new Option(`${selected} (saved value)`,selected));
  if(selected)select.value=selected;
 }
 function renderLevels(){
  levelsRoot.replaceChildren();
  if(!levels.length){levelsRoot.append(element('p','No levels have been configured.'));return;}
  const {table,body}=registryTable('Levels',canWrite?['Actions','Level','Game fee']:['Level','Game fee']);
  table.classList.add('settings-level-table');
  for(const level of levels){
   const row=element('tr'),entry=element('th');entry.scope='row';entry.className='registry-entry';
   const sport=level.sport||'Not assigned';
   const displayName=`${sport} ${level.name}`;
   entry.append(element('h4',level.name),element('p',sport));
   const state=element('span',level.active?'Active':'Inactive');
   state.className=level.active?'settings-level-state':'settings-level-state inactive';
   entry.append(state);
   if(canWrite){
    const {cell,actions}=registryActions();
    actions.classList.add('mobile-level-actions');
    const toggle=element('button');toggle.type='button';
    toggle.className=`registry-icon level-switch${level.active?' is-active':''}`;
    const label=level.active?'Deactivate':'Activate';
    toggle.title=label;toggle.setAttribute('aria-label',`${label} ${displayName}`);
    toggle.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="2" y="6" width="20" height="12" rx="6"/><circle cx="'+(level.active?16:8)+'" cy="12" r="3.5"/></svg>';
    toggle.onclick=()=>toggleLevel(level);
    actions.append(toggle,registryAction('Edit',displayName,()=>openLevel(level)),registryAction('Delete',displayName,()=>deleteLevel(level)));
    row.append(cell);
   }
   const fee=element('td',levelCurrency.format(Number(feeText(level.gameFee))));fee.className='registry-money';
   row.append(entry,fee);body.append(row);
  }
  levelsRoot.append(table);syncWriteState();
 }
 function openLevel(level=null){
  editingLevel=level;
  levelForm.reset();
  renderLevelSports(level?.sport||'');
  levelForm.elements.namedItem('name').value=level?.name??'';
  levelForm.elements.namedItem('gameFee').value=feeText(level?.gameFee);
  root.querySelector('#mobile-level-dialog-title').textContent=level?'Edit level':'Add level';
  setMessage(levelMessage,'');
  levelDialog.showModal();
 }
 addLevel.onclick=()=>openLevel();
 root.querySelector('#mobile-level-cancel').onclick=()=>levelDialog.close();
 levelDialog.addEventListener('cancel',event=>{if(busy)event.preventDefault();});
 async function write(action,target=message){
  if(!canWrite||busy)return;
  busy=true;syncWriteState();setMessage(target,'Saving…');
  try{await action();}
  catch(error){setMessage(target,error.message||'Unable to save. Your values are unchanged; correct them or retry.','error');}
  finally{busy=false;syncWriteState();}
 }
 async function toggleLevel(level){
  const path=level.active?'level-inactive':'level-active';
  await write(async()=>{
   const response=await apiRequest(url(`/api/mobile/settings/${path}`),'POST',{version:level.version,id:level.id,name:level.name});
   if(response.status<200||response.status>=300)throw new Error(messageText(response));
   if(await load(true))setMessage(message,response.data?.message||`${level.name} is now ${level.active?'inactive':'active'}.`,'success');
  });
 }
 async function deleteLevel(level){
  if(!window.confirm(`Delete level ${level.name}? Levels used by games cannot be deleted.`))return;
  const params=new URLSearchParams({id:level.id,version:level.version});
  await write(async()=>{
   const response=await apiRequest(`${url('/api/mobile/settings/levels')}?${params}`,'DELETE');
   if(response.status<200||response.status>=300)throw new Error(messageText(response));
   if(await load(true))setMessage(message,`${level.name} deleted successfully.`,'success');
  });
 }
 async function load(force=false){
  if(busy&&!force)return false;
  if(!force)notifications.load();
  setMessage(message,'Loading settings…');
  try{
   const [sportsResponse,supportedResponse,levelsResponse]=await Promise.all([
    apiRequest(url('/api/mobile/settings/sports')),
    apiRequest(url('/api/mobile/settings/supported-sports')),
    apiRequest(url('/api/mobile/settings/levels'))
   ]);
   for(const response of [sportsResponse,supportedResponse,levelsResponse])if(response.status!==200)throw new Error(messageText(response));
   sports=(Array.isArray(sportsResponse.data)?sportsResponse.data:[]).map(item=>({id:item.id??item.ID,name:item.name??item.Name,active:item.active??item.Active}));
   savedSupported=new Set(Array.isArray(supportedResponse.data)?supportedResponse.data:[]);
   selectedSupported=new Set(savedSupported);
   levels=(Array.isArray(levelsResponse.data)?levelsResponse.data:[]).map(level=>({...level,gameFee:level.gameFee??level.GameFee??0}));
   renderSports();renderLevelSports();renderLevels();setMessage(message,'');
   return true;
  }catch(error){setMessage(message,error.message||'Unable to load settings. Reopen this page to retry.','error');return false;}
 }
 root.querySelector('#mobile-save-sports').addEventListener('click',()=>write(async()=>{
  const selected=[...selectedSupported].sort((a,b)=>a.localeCompare(b));
  const response=await apiRequest(url('/api/mobile/settings/supported-sports'),'POST',selected);
  if(response.status<200||response.status>=300)throw new Error(messageText(response));
  savedSupported=new Set(selected);renderLevelSports();setMessage(message,'Supported sports saved.','success');
 }));
 root.querySelector('#mobile-cancel-sports').addEventListener('click',()=>{
  selectedSupported=new Set(savedSupported);renderSports();renderLevelSports();setMessage(message,'');
 });
 levelForm.addEventListener('submit',async event=>{
  event.preventDefault();
  const name=levelForm.elements.namedItem('name').value.trim(),sport=levelForm.elements.namedItem('sport').value;
  const fee=levelForm.elements.namedItem('gameFee');
  if(!name){setMessage(levelMessage,'Level name is required.','error');return;}
  if(!sport){setMessage(levelMessage,'Select a sport for this level.','error');return;}
  if(!fee.value)fee.value='0.00';
  if(!fee.checkValidity()){fee.reportValidity();return;}
  const gameFee=feeText(fee.value);fee.value=gameFee;
  const level=editingLevel;
  const payload=level?{version:level.version,id:level.id,name,sport,gameFee}:{id:name,name,sport,gameFee};
  await write(async()=>{
   const response=await apiRequest(url('/api/mobile/settings/levels'),level?'PUT':'POST',payload);
   if(level?(response.status<200||response.status>=300):response.status!==201)throw new Error(messageText(response));
   levelDialog.close();
   if(await load(true))setMessage(message,level?'Level saved successfully.':'Level added inactive. Activate it before selecting it on a game.','success');
  },levelMessage);
 });
 return {load,setCanWrite(value){notifications.setCanWrite(value);canWrite=value;syncWriteState();},clear(){
  notifications.clear();
  sports=[];levels=[];savedSupported.clear();selectedSupported.clear();supported.replaceChildren();levelsRoot.replaceChildren();
  editingLevel=null;levelDialog.close();levelForm.reset();
  setMessage(message,'');
 }};
}
