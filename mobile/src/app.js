import {App} from '@capacitor/app';
import {bindAskRefLedger} from './ask-ref-ledger.js';
import {loadCatalog,bindGameFilters} from './catalog.js';
import {version as appVersion} from '../package.json';
document.getElementById('app-version').textContent=`Version ${appVersion}`;
import {createExpenses} from './expenses.js';
import {changeGameStatuses} from './game-status.js';
import {createGameActions} from './game-actions.js';
import {bulkGames} from './game-bulk.js';
import {editGame} from './game-editor.js';
import {responseError} from './game-data.js';
import { Browser } from '@capacitor/browser';
import {login, logout, apiGet, apiRequest, registerAccount, sessionEndedEvent} from './auth.js';
import {createAnnouncementBanner,startAnnouncementLoop,announcementURL} from './announcements.js';
import {config} from './config.js';
import {summarize,dashboardURL,assignmentEarnings,googleMapsSearchURL} from './data.js';
import {pendingGameWindow,countPendingGames} from './pending-games.js';
import {createReports} from './reports.js';
import {createPayments} from './payments.js';
import {createSettings} from './settings.js';
import {createCatalogManagement} from './catalog-management.js';
import {appendGameEmailButton,closeGameEmail,openGameEmail} from '../../internal/html/components/game-email.js';
import {createOfficialText,minimumGroupTextRecipients,officialContactLookup,smsPhone,textRecipientsFromContacts} from './official-text.js';
import {Capacitor,registerPlugin} from '@capacitor/core';

const $=id=>document.getElementById(id),
 currency=n=>new Intl.NumberFormat('en-US',{
  style:'currency',
  currency:'USD'
 }).format(n);

let busy=false,authBusy=false,generation=0,canWrite=false,activePage='games';
const expenses=createExpenses();
let gameFilters=bindGameFilters($('filters'),{sports:[],associations:[],sites:[],levels:[]});
const reports=createReports($('reports-root'));
const payments=createPayments($('payments-root'));
const settings=createSettings($('settings-root'));
const clearHelp=bindAskRefLedger($('help-form'),$('help-result'),{
 canCreate:()=>canWrite,
 openCatalog:(type,values,onSaved)=>catalogs[`${type}s`].openCreate(values,onSaved),
 showGames:async(filters,created)=>{
  if(busy||authBusy)throw new Error('Please wait for Ref Ledger to finish loading.');
  $('filters').reset();
  gameFilters.clearAll();
  for(const [key,value] of Object.entries(filters))gameFilters.setValues(key,[value]);
  showPage('games');
  await load(created);
 }
});
async function loadOfficialDirectory(){
 const response=await apiGet(new URL('/api/mobile/officials',config.apiBase).href);
 if(response.status!==200||(response.data!==null&&!Array.isArray(response.data)))throw new Error('Unable to load officials.');
 return response.data??[];
}
async function refreshOfficialFilter(current){
 const officials=await loadOfficialDirectory();
 if(current===generation)gameFilters.updateOfficials(officials);
 return officials;
}
const officialText=createOfficialText($('official-text-dialog'),loadOfficialDirectory);

const catalogs=Object.fromEntries([['officials','official'],['associations','association'],['sites','site']].map(([page,type])=>[page,createCatalogManagement(type,$(`${page}-root`),async()=>{
 const current=generation;
 if(type==='official'){await refreshOfficialFilter(current);return;}
 const catalog=await loadCatalog();
 if(current===generation)gameFilters.updateCatalog(catalog);
},undefined,async()=>(await loadCatalog()).associations)]));
const closeMenu=()=>{$('menu-options').hidden=true;$('menu-toggle').setAttribute('aria-expanded','false');};
function showPage(page){
 activePage=page;closeMenu();
 const titles={games:'Games',expenses:'Expenses',reports:'Reports',payments:'Payments',officials:'Officials',associations:'Associations',sites:'Sites',settings:'Settings',help:'Ask Ref Ledger',contact:'Contact'};
 $('page-title').textContent=titles[page];
 $('dashboard').hidden=page!=='games';
 for(const p of Object.keys(titles)){
  const section=$(`${p}-page`);
  if(section)section.hidden=page!==p;
  const nav=$(`nav-${p}`);
  if(nav){if(p===page)nav.setAttribute('aria-current','page');else nav.removeAttribute('aria-current');}
 }
 message('');
 if(page==='expenses')expenses.load();
 if(page==='reports')reports.load();
 if(page==='payments')payments.load();
 if(page==='settings')settings.load();
 if(catalogs[page])catalogs[page].load();
}
$('menu-toggle').onclick=()=>{const open=$('menu-options').hidden;$('menu-options').hidden=!open;$('menu-toggle').setAttribute('aria-expanded',String(open));};
$('nav-games').onclick=()=>showPage('games');
$('nav-expenses').onclick=()=>showPage('expenses');
$('nav-reports').onclick=()=>showPage('reports');
$('nav-payments').onclick=()=>showPage('payments');
$('nav-settings').onclick=()=>showPage('settings');
$('nav-help').onclick=()=>showPage('help');
$('nav-contact').onclick=()=>showPage('contact');
for(const page of Object.keys(catalogs))$(`nav-${page}`).onclick=()=>showPage(page);
document.addEventListener('keydown',e=>{if(e.key==='Escape')closeMenu();});
document.addEventListener('click',e=>{if(!$('navigation').contains(e.target))closeMenu();});
const refreshGameCatalog=()=>{const current=generation;return (catalog,officials)=>{if(current===generation){gameFilters.updateCatalog(catalog);gameFilters.updateOfficials(officials);}};};
$('add-game').onclick=()=>editGame(null,async()=>{await load();message('Game added successfully. Adjust the filters if it is not shown.');},refreshGameCatalog());
const gameActions=createGameActions({container:$('games'),
 onEdit:g=>editGame(g,async text=>{await load();message(text);},refreshGameCatalog()),
 onDelete:g=>bulkGames([g],'DELETE',load),
 onBulk:(games,method)=>bulkGames(games,method,load),
 onStatus:(games,status)=>changeGameStatuses(games,status,load)
});

function updateControls() {
 for (const id of ['login','reauth','logout','refresh']) $(id).disabled=busy||authBusy;
 signupButton.disabled=busy||authBusy;
 gameActions.setDisabled(busy||authBusy||!canWrite);
 for(const id of ['menu-toggle','nav-games','nav-expenses','nav-reports','nav-payments','nav-officials','nav-associations','nav-sites','nav-settings','nav-help','nav-contact','clear-game-filters'])$(id).disabled=busy||authBusy;
 $('add-game').disabled=busy||authBusy||!canWrite;
 reports.setCanWrite(canWrite);
 payments.setCanWrite(canWrite);
 settings.setCanWrite(canWrite);
 for(const catalog of Object.values(catalogs))catalog.setCanWrite(canWrite);
}

const announcements=createAnnouncementBanner({banner:$('announcement-banner'),text:$('announcement-text'),more:$('announcement-more'),dialog:$('announcement-dialog'),body:$('announcement-body'),close:$('announcement-close'),clear:$('announcement-clear'),status:$('announcement-status'),
 dismiss:async id=>{
  const response=await apiRequest(new URL('/api/mobile/announcements/dismiss',config.apiBase).toString(),'POST',{id});
  if(response.status!==204)throw new Error('Dismissal failed');
 },
 watch:apply=>startAnnouncementLoop({apply,request:known=>apiRequest(announcementURL(config.apiBase,known),'GET',undefined,{},35000)})});

function showPendingCounts({today='—',tomorrow='—',week='—'}={},error=''){
 $('pending-today').textContent=today;
 $('pending-tomorrow').textContent=tomorrow;
 $('pending-week').textContent=week;
 const status=$('pending-games-message');
 status.textContent=error;
 status.hidden=!error;
}

async function loadPendingCounts(current){
 try{
  const window=pendingGameWindow();
  const response=await apiGet(dashboardURL(config.apiBase,{
   status:'Pending',begindate:window.today,enddate:window.through
  }));
  if(current!==generation)return;
  if(response.status===404&&response.data?.message==='No games were found matching your search criteria.'){
   showPendingCounts({today:0,tomorrow:0,week:0});
   return;
  }
  if(response.status!==200||!Array.isArray(response.data))throw new Error('Invalid pending games response');
  showPendingCounts(countPendingGames(response.data,window));
 }catch{
  if(current===generation)showPendingCounts(undefined,'Unable to load pending counts. Tap Refresh to retry.');
 }
}

function clearDashboard() {
 announcements.stop();
 officialText.close();
 closeGameEmail();
 ++generation;
 showPendingCounts();
 $('filters').reset();gameFilters.clearAll();gameFilters.updateOfficials([]);gameFilters.setValues('status',['Pending']);
 clearHelp();$('help-page').hidden=true;
 clearContact();$('contact-page').hidden=true;
 expenses.clear();reports.clear();payments.clear();settings.clear();canWrite=false;activePage='games';$('page-title').textContent='Games';$('navigation').hidden=true;$('expenses-page').hidden=true;closeMenu();
 $('reports-page').hidden=true;$('payments-page').hidden=true;$('settings-page').hidden=true;
 for(const [page,catalog] of Object.entries(catalogs)){catalog.clear();$(`${page}-page`).hidden=true;}
 gameActions.reset();
 $('games').replaceChildren();
 for (const id of ['assignments','gameCount','earnings']) $(id).textContent='—';
 $('dashboard').hidden=true;
 $('signin').hidden=false;
 $('logout').hidden=true;
}

function message(text){
 $('message').textContent=text;
}

const phoneDialer=registerPlugin('PhoneDialer');

function appendContactActions(line, person, game) {
 if(!person?.phone)return;
 const actions=document.createElement('span');
 actions.className='contact-actions';
 const text=document.createElement('button');
 text.type='button';
 text.setAttribute('aria-label',`Text ${person.name}`);
 text.title=`Text ${person.name}`;
 text.innerHTML='<span aria-hidden="true">💬</span>';
 text.onclick=()=>officialText.openIndividual(person,game);

 const call=document.createElement('a');
 call.href=`tel:${person.phone}`;
 call.setAttribute('aria-label',`Call ${person.name}`);
 call.title=`Call ${person.name}`;
 call.innerHTML='<span aria-hidden="true">📞</span>';
 call.onclick=async event=>{
  if(Capacitor.getPlatform()!=='android')return;
  event.preventDefault();
  try{
   await phoneDialer.open({phone:person.phone});
  }catch{
   message('Unable to open the phone dialer.');
  }
 };
 actions.append(text,call);
 line.append(actions);
}

const contactForm=$('contact-form');
const contactEmail=contactForm.elements.email;
const contactStatus=contactForm.querySelector('[role="status"]');
const contactSubmit=contactForm.querySelector('button[type="submit"]');
let contactRequest=0;

function clearContact(){
 contactRequest++;
 contactEmail.defaultValue='';
 contactForm.reset();
 contactStatus.textContent='';
 contactSubmit.disabled=false;
}

contactForm.onsubmit=async event=>{
 event.preventDefault();
 if(contactSubmit.disabled)return;
 const current=++contactRequest;
 const {email,message}=contactForm.elements;
 const draft=message.value;
 contactSubmit.disabled=true;
 contactStatus.textContent='Sending…';
 try{
  const url=new URL('/api/mobile/contact',config.apiBase);
  const response=await apiRequest(url.href,'POST',{email:email.value,message:draft}, {}, 35000);
  if(current!==contactRequest)return;
  if(response.status!==200||!response.data?.message){
   throw new Error(response.data?.error||'Unable to confirm submission. Your message is still in the form.');
  }
  if(message.value===draft)message.value='';
  contactStatus.textContent=response.data.message;
 }catch(error){
  if(current===contactRequest)contactStatus.textContent=error.message||'Unable to submit your message.';
 }finally{
  if(current===contactRequest)contactSubmit.disabled=false;
 }
};

async function mobileGameEmailRequest(query, method, payload){
 const url=new URL('/api/mobile/game-email',config.apiBase);
 url.search=query.toString();
 const response=await apiRequest(url.href,method,payload,{},35000);
 if(response.status<200||response.status>=300){
  throw new Error(response.data?.error||responseError(response));
 }
 return response.data;
}

function addGameEmail(container,game,kind,label,officialId=''){
 if(!canWrite)return;
 appendGameEmailButton(container,label,()=>openGameEmail(
  {id:String(game.GameId),association:game.Association},kind,officialId,mobileGameEmailRequest
 ),kind==='officials');
}

function render(games, officials){
 const findContact=officialContactLookup(officials);
 const emailOfficialIds=new Set(officials.filter(official=>official.HasEmail).map(official=>String(official.Id)));
 gameActions.reset(games);
 const totals=summarize(games);
 $('assignments').textContent=totals.assignments;
 $('gameCount').textContent=totals.games;
 $('earnings').textContent=currency(totals.earnings);
 $('games').replaceChildren();

 for(const g of games){
  const card=document.createElement('article');
  card.className='game';

  for(const [tag,text] of [
   ['small',`${g.Status} · ${g.Sport} · ${g.Level}`],
   ['h2',`${g.Date} · ${g.Time}`],
   ['p',(()=>{const count=Number(g.NumOfGames??g.numOfGames??0);return Number.isFinite(count)&&count>=0?`${count} ${count===1?'game':'games'}`:'Game count unavailable';})()],
   ['p',`${g.Home||'—'} vs ${g.Visitor||'—'}`],
   ['p',`${g.Association} · Game ${g.GameId}`],
   ['strong',currency(assignmentEarnings(g))]
  ]){
   const el=document.createElement(tag);
   el.textContent=text??'';
   card.append(el);
  }

  const siteLine=document.createElement('p');
  const siteAddress=String(g.SiteAddress??g.siteAddress??'').trim();
  if(siteAddress){
   const siteLink=document.createElement('a');
   siteLink.href=googleMapsSearchURL(siteAddress);
   siteLink.target='_blank';
   siteLink.rel='noopener noreferrer';
   siteLink.textContent=g.Site||'—';
   siteLine.append(siteLink);
  }else{
   siteLine.textContent=g.Site||'—';
  }
  siteLine.append(document.createTextNode(` · Field: ${g.Field||'—'}`));
  card.insertBefore(siteLine,card.children[3]||null);

  for(const official of g.Officials||[]){
   const el=document.createElement('p');
   const contact=findContact(official);
   el.textContent=`${official.title||''}: ${official.name||contact?.name||'Unassigned'}`;
   appendContactActions(el,contact,g);
   if(canWrite&&emailOfficialIds.has(String(official.officialId))){
    const emailAction=document.createElement('span');emailAction.className='contact-actions';
    addGameEmail(emailAction,g,'official',`Email ${official.name||contact?.name||'official'}`,String(official.officialId));
    el.append(emailAction);
   }
   card.append(el);
  }

  const assigned=(g.Officials??[]).filter(official=>official.officialId);
  if(assigned.length){
   const {recipients}=textRecipientsFromContacts(assigned,findContact);
   const actions=document.createElement('span');
   actions.className='contact-actions';
   if(recipients.length>=minimumGroupTextRecipients){
    const groupText=document.createElement('button');
    groupText.type='button';
    groupText.title='Group text officials';
    groupText.setAttribute('aria-label',groupText.title);
    groupText.innerHTML='<span class="group-text-icon" aria-hidden="true"><span>💬</span><span>💬</span></span>';
    groupText.onclick=()=>officialText.open(g,assigned);
    actions.append(groupText);
   }
   const assignedEmailIds=new Set(assigned
    .map(official=>String(official.officialId))
    .filter(id=>emailOfficialIds.has(id)));
   if(assignedEmailIds.size>=2){
    addGameEmail(actions,g,'officials','Email group of officials');
   }
   if(actions.childElementCount)card.append(actions);
  }

  const assignor=String(g.Assignor??'').trim();
  if(assignor){
   const assignorLine=document.createElement('p');
   assignorLine.textContent=`Assignor: ${assignor}`;
   if(assignor.toLowerCase()!=='unassigned'){
    appendContactActions(assignorLine,{name:assignor,phone:smsPhone(g.AssignorPhone)});
    if(canWrite&&g.AssignorHasEmail){
     const emailAction=document.createElement('span');emailAction.className='contact-actions';
     addGameEmail(emailAction,g,'assignor',`Email ${assignor}`);
     assignorLine.append(emailAction);
    }
   }
   card.append(assignorLine);
  }

  gameActions.decorate(card,g);
  $('games').append(card);
 }

 $('signin').hidden=true;
 $('dashboard').hidden=activePage!=='games';
 $('navigation').hidden=false;
 $('logout').hidden=false;
 announcements.start();
 message(games.length?'':'No games match these filters.');
}

let freshSignInRequired=false;

async function load(created = []){
 if(busy||freshSignInRequired)return;
 busy=true;
 const current=++generation;
 message('Loading games…');
 updateControls();

 try{
  const formData=new FormData($('filters'));
  const filters=Object.fromEntries(formData.entries());
  for(const key of ['status','sport','association','assignor','site','level','official'])filters[key]=formData.getAll(key);

  if(filters.begindate && filters.enddate &&
     filters.begindate>filters.enddate){
   throw new Error('The through date must follow the from date.');
  }

    const url = dashboardURL(config.apiBase, filters);
  let r = await apiGet(url);

  if (current !== generation) return;

  if (r.status === 403) {
   const setup = await registerAccount();

   if (current !== generation) return;

   if (setup.status === 204) {
    r = await apiGet(url);
   } else if (setup.status === 403) {
    throw new Error('Verify your email in Auth0, then sign in again. If you already verified it, contact Ref Ledger support.');
   } else if (setup.status === 409 && typeof setup.data === 'string') {
    throw new Error(setup.data.trim());
   } else if (setup.status === 502) {
    throw new Error('Could not verify your Auth0 profile. Sign in again and retry.');
   } else if (setup.status === 503) {
    throw new Error('Account setup is temporarily unavailable. Please try again.');
   } else if (setup.status === 401) {
    throw new Error('Your session expired. Sign out and sign in again.');
   } else {
    throw new Error('Unable to set up your account. Please retry or contact Ref Ledger support.');
   }
  }
  
  console.log('Dashboard response:', {
    status: r.status,
    dataIsArray: Array.isArray(r.data),
    dataType: typeof r.data
  });

  if(current!==generation)return;

  if(r.status===404 && r.data?.message === 'No games were found matching your search criteria.'){
   r={status:200,data:[]};
  }

  if(r.status===401){
   throw new Error('Your session expired. Sign out and sign in again.');
  }

  if(r.status===403){
   throw new Error('Your mobile identity has not been linked to an authorized Ref Ledger account.');
  }

  if(r.status!==200||!Array.isArray(r.data)){
   throw new Error('Unable to load games. Check your connection and retry.');
  }

  const access=await apiGet(new URL('/api/mobile/access',config.apiBase).href);
  if(current!==generation)return;
  canWrite=access.status===200&&access.data?.canWrite===true;
  if(access.status===200){
   // Setting the default preserves a reply address the user has edited.
   contactEmail.defaultValue=access.data?.contactEmail??'';
  }
  const catalog=await loadCatalog();
  if(current!==generation)return;
  gameFilters.updateCatalog(catalog);
  let officialDirectoryFailed=false;
  const officials=await refreshOfficialFilter(current).catch(()=>{
   officialDirectoryFailed=true;
   return [];
  });
  if(current!==generation)return;
  render(r.data,officials);
  if(Array.isArray(created)&&created.length){
   message(`Added ${created.join(" and ")}. ${r.data.length?"See the filtered results below.":"No games match these filters yet."}`);
  }
  if(officialDirectoryFailed)message('Unable to load official contacts or the Official filter. Tap Refresh to retry.');
  await loadPendingCounts(current);
 }catch(error){
  if(current===generation){
   gameActions.reset();
   $('games').replaceChildren();
   $('assignments').textContent='—';
   $('gameCount').textContent='—';
   $('earnings').textContent='—';
   message(error.message||'Unable to connect. Please retry.');
  }
 }finally{
  busy=false;
  updateControls();
 }
}

const signupButton = document.createElement('button');
signupButton.type = 'button';
signupButton.className = 'secondary';
signupButton.textContent = 'Create account';
$('login').after(signupButton);

async function openAuth(signup, forceCredentials=false) {
 if (busy || authBusy) return;
 authBusy=true;
 updateControls();
 message(signup ? 'Opening account signup…' : 'Opening secure sign-in…');

 try {
  if (forceCredentials) {
   clearDashboard();
   $('filters').reset();
   await logout();
  }
  await login(signup,forceCredentials);
  freshSignInRequired=false;
  await load();
 } catch (error) {
  // Show only a plugin error identifier.
  const detail = `${error?.code ?? ''} ${error?.message ?? ''}`;
  const code = detail.match(/\bERR_[A-Z0-9_]+\b/)?.[0];
  message(`Sign-in failed: ${code || 'No plugin error code returned'}`);
 } finally {
  authBusy=false;
  updateControls();
 }
}

$('login').onclick = () => openAuth(false,freshSignInRequired);
signupButton.onclick = async () => {
 signupButton.disabled = true;
 try {
  const url = new URL('/mobile/create-account', config.apiBase);
  if (url.protocol !== 'https:') throw new Error('HTTPS is required.');
  await Browser.open({ url: url.href });
 } catch {
  message('Could not open the account page. Please try again.');
 } finally {
  signupButton.disabled = false;
 }
};

$('reauth').onclick=()=>openAuth(false,true);

$('refresh').onclick=load;

$('filters').onsubmit=e=>{
 e.preventDefault();
 load();
};
$('clear-game-filters').onclick=()=>{
 $('filters').reset();
 gameFilters.clearAll();
 load();
};

$('logout').onclick=async()=>{
 if (busy || authBusy) return;
 authBusy=true;
 updateControls();
 clearDashboard();
 message('Signing out…');
 try {
  const revoked=await logout();
  message(revoked ? 'Signed out.' : 'Signed out on this device. Server revocation could not be confirmed.');
 } catch {
  message('Could not finish signing out. Please retry.');
 } finally {
  authBusy=false;
  updateControls();
 }
};

globalThis.addEventListener(sessionEndedEvent,()=>{
 clearDashboard();
 for(const dialog of document.querySelectorAll('dialog[open]')){
  dialog.close();
  if(dialog.parentElement===document.body)dialog.remove();
 }
 message('Your session ended. Please sign in again.');
 updateControls();
});

// Restore only inside a native build. Browser mode never reads or stores tokens.
async function restoreNativeSession(){
 if(Capacitor.getPlatform()==='android'){
  const showSignIn = url => {
   if(url!=='refledger://sign-in'&&url!=='refledger://sign-in/')return;
   freshSignInRequired=true;
   clearDashboard();
   message('Sign in with your current password.');
   updateControls();
  };
  await App.addListener('appUrlOpen',event=>showSignIn(event.url));
  const launch=await App.getLaunchUrl();
  showSignIn(launch?.url);
 }
 await load();
}

if(Capacitor.isNativePlatform())restoreNativeSession().catch(()=>load());
