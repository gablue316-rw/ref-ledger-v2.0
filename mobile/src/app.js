import {clearReminders,registerReminders} from './pending-reminders.js';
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
import {inputDate,responseError} from './game-data.js';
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

let busy=false,authBusy=false,generation=0,canWrite=false,activePage='overview';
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
const pageTitles={overview:'Dashboard',games:'Games',expenses:'Expenses',reports:'Reports',payments:'Payments',officials:'Officials',associations:'Associations',sites:'Sites',settings:'Settings',help:'Ask Ref Ledger',contact:'Contact'};
function showPage(page){
 activePage=page;
 $('page-title').textContent=pageTitles[page];
 for(const p of Object.keys(pageTitles)){
  $(`${p}-page`).hidden=page!==p;
  const nav=$(`nav-${p}`);
  if(p===page)nav.setAttribute('aria-current','page');else nav.removeAttribute('aria-current');
 }
 message('');
 if(page==='expenses')expenses.load();
 if(page==='reports')reports.load();
 if(page==='payments')payments.load();
 if(page==='settings')settings.load();
 if(catalogs[page])catalogs[page].load();
 window.scrollTo(0,0);
}
for(const page of Object.keys(pageTitles)){
 $(`nav-${page}`).onclick=()=>showPage(page);
}
$('view-all-games').onclick=()=>showPage('games');
$('refresh-overview').onclick=()=>load();
const refreshGameCatalog=()=>{const current=generation;return (catalog,officials)=>{if(current===generation){gameFilters.updateCatalog(catalog);gameFilters.updateOfficials(officials);}};};
$('add-game').onclick=()=>editGame(null,async()=>{await load();message('Game added successfully. Adjust the filters if it is not shown.');},refreshGameCatalog());
const gameActions=createGameActions({container:$('games'),selectionToggle:$('select-games'),
 onEdit:g=>editGame(g,async text=>{await load();message(text);},refreshGameCatalog()),
 onDelete:g=>bulkGames([g],'DELETE',load),
 onStatus:(games,status)=>changeGameStatuses(games,status,load)
});

function updateControls() {
 for (const id of ['login','reauth','logout','refresh']) $(id).disabled=busy||authBusy;
 signupButton.disabled=busy||authBusy;
 gameActions.setDisabled(busy||authBusy||!canWrite);
 for(const id of [...Object.keys(pageTitles).map(page=>`nav-${page}`),'clear-game-filters','view-all-games','refresh-overview'])$(id).disabled=busy||authBusy;
 for(const button of document.querySelectorAll('#upcoming-list button,[data-pending-range],#game-filter-toggle'))button.disabled=busy||authBusy;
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

function setGameFilterPanel(open){
 $('filters').hidden=!open;
 $('game-filter-toggle').setAttribute('aria-expanded',String(open));
}

$('game-filter-toggle').onclick=()=>setGameFilterPanel($('filters').hidden);
for(const button of document.querySelectorAll('[data-pending-range]')){
 button.onclick=()=>{
  if(busy||authBusy)return;
  const {today,tomorrow,through}=pendingGameWindow();
  const [from,end]={today:[today,today],tomorrow:[tomorrow,tomorrow],week:[today,through]}[button.dataset.pendingRange];
  resetGameFilters();
  const fields=$('filters').elements;
  fields.begindate.value=from;
  fields.enddate.value=end;
  showPage('games');
  setGameFilterPanel(true);
  load();
 };
}

function showPendingCounts({today='—',tomorrow='—',week='—'}={},error=''){
 for(const [key,count] of Object.entries({today,tomorrow,week})){
  for(const node of document.querySelectorAll(`[data-pending="${key}"]`))node.textContent=count;
 }
 for(const node of document.querySelectorAll('[data-pending-message]')){
  node.textContent=error;
  node.hidden=!error;
 }
}

function renderUpcoming(games){
 const totals=games?summarize(games):null;
 $('upcoming-assignments').textContent=totals?.assignments??'—';
 $('upcoming-games').textContent=totals?.games??'—';
 $('upcoming-earnings').textContent=totals?currency(totals.earnings):'—';
 const list=$('upcoming-list');
 list.replaceChildren();
 if(!games)return;
 if(!games.length){list.textContent='No upcoming pending assignments.';return;}
 for(const game of games){
  const button=document.createElement('button');
  button.type='button';
  button.className='upcoming-card';
  button.disabled=busy||authBusy;
  const site=document.createElement('strong');
  site.textContent=game.Site||'Site unavailable';
  const schedule=document.createElement('span');
  schedule.textContent=[game.Date,game.Time].filter(Boolean).join(' · ');
  const association=document.createElement('span');
  association.textContent=game.Association;
  button.append(site,schedule,association);
  const position=orderedOfficials(game).find(official=>isSignedInOfficial(official))?.title;
  if(position){
   const role=document.createElement('small');
   role.className='upcoming-role';
   role.textContent=position;
   button.append(role);
  }
  button.onclick=async()=>{
   const openDetails=()=>{
    const card=[...$('games').querySelectorAll('.game[data-game-id]')].find(card=>card.dataset.gameId===String(game.GameId)&&card.dataset.association===game.Association);
    const toggle=card?.querySelector('.game-details-toggle');
    if(!toggle)return false;
    if(toggle.getAttribute('aria-expanded')==='false')toggle.click();
    toggle.focus({preventScroll:true});
    card.scrollIntoView({block:'start'});
    return true;
   };
   showPage('games');
   if(openDetails())return;
   resetGameFilters();
   await load();
   if(activePage==='games')openDetails();
  };
  list.append(button);
 }
}

async function loadPendingCounts(current){
 try{
  const window=pendingGameWindow();
  const response=await apiGet(dashboardURL(config.apiBase,{status:'Pending',begindate:window.today}));
  if(current!==generation)return;
  let games=response.data;
  if(response.status===404&&response.data?.message==='No games were found matching your search criteria.'){
   games=[];
  }else if(response.status!==200||!Array.isArray(games)){
   throw new Error('Invalid pending games response');
  }
  const upcoming=games.filter(game=>game.Status==='Pending'&&inputDate(game.Date.split(' ')[0])>=window.today);
  showPendingCounts(countPendingGames(upcoming,window));
  renderUpcoming(upcoming);
 }catch{
  if(current===generation){
   showPendingCounts(undefined,'Unable to load upcoming games. Tap Refresh to retry.');
   renderUpcoming();
  }
 }
}

function resetGameFilters(){
 $('filters').reset();
 gameFilters.clearAll();
 gameFilters.setValues('status',['Pending']);
}

function clearDashboard() {
 announcements.stop();
 officialText.close();
 closeGameEmail();
 ++generation;
 showPendingCounts();
 renderUpcoming();
 signedInOfficialId='';
 setGameFilterPanel(false);
 resetGameFilters();
 gameFilters.updateOfficials([]);
 clearHelp();$('help-page').hidden=true;
 clearContact();$('contact-page').hidden=true;
 expenses.clear();reports.clear();payments.clear();settings.clear();canWrite=false;activePage='overview';$('page-title').textContent=pageTitles.overview;$('navigation').hidden=true;$('expenses-page').hidden=true;
 $('reports-page').hidden=true;$('payments-page').hidden=true;$('settings-page').hidden=true;
 for(const [page,catalog] of Object.entries(catalogs)){catalog.clear();$(`${page}-page`).hidden=true;}
 gameActions.reset();
 $('games').replaceChildren();
 for (const id of ['assignments','gameCount','earnings']) $(id).textContent='—';
 $('overview-page').hidden=true;
 $('games-page').hidden=true;
 $('signin').hidden=false;
 $('logout').hidden=true;
}

function message(text){
 $('message').textContent=text;
}

const phoneDialer=registerPlugin('PhoneDialer');

function appendContactActions(line, person, game, isSelf=false) {
 if(!person?.phone)return;
 const actions=document.createElement('span');
 actions.className='contact-actions';
 const text=document.createElement('button');
 text.type='button';
 text.setAttribute('aria-label',`Text ${person.name}`);
 text.title=`Text ${person.name}`;
 text.innerHTML='<span aria-hidden="true">💬</span>';
 text.onclick=()=>officialText.openIndividual(person,game);
 actions.append(text);
 line.append(actions);
 if(isSelf)return;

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
 actions.append(call);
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

function addGameEmail(container,game,kind,label,officialId='',crewIds){
 if(!canWrite)return;
 const request=crewIds?async(query,method,payload)=>{
  const data=await mobileGameEmailRequest(query,method,payload);
  return method==='GET'?data.filter(contact=>crewIds.has(String(contact.id))):data;
 }:mobileGameEmailRequest;
 appendGameEmailButton(container,label,()=>openGameEmail(
  {id:String(game.GameId),association:game.Association},kind,officialId,request
 ),kind==='officials');
 if(kind==='officials')container.lastElementChild.append(' Group email');
}

let signedInOfficialId='';
function isSignedInOfficial(official){
 return signedInOfficialId!==''&&String(official.officialId)===signedInOfficialId;
}
async function resolveSignedInOfficial(email){
 const normalized=String(email??'').trim().toLowerCase();
 if(!normalized)return '';
 try{
  const response=await apiGet(new URL('/api/mobile/catalog/records/official',config.apiBase).href);
  if(response.status!==200||!Array.isArray(response.data))return '';
  const matching=response.data.filter(record=>String(record.email??'').trim().toLowerCase()===normalized);
  return matching.length===1?String(matching[0].id??''):'';
 }catch{
  return '';
 }
}
function orderedOfficials(game){
 return [...(game.Officials??[])].sort((a,b)=>{
  if(String(game.Sport).toLowerCase()==='basketball'){
   const order={R:0,U1:1,U2:2};
   const rank=(order[String(a.title).toUpperCase()]??3)-(order[String(b.title).toUpperCase()]??3);
   if(rank)return rank;
  }
  return (a.displayOrder??0)-(b.displayOrder??0);
 });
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
  card.dataset.gameId=String(g.GameId);
  card.dataset.association=g.Association;
  const head=document.createElement('div');
  head.className='game-card-head';
  const info=document.createElement('div');
  const title=document.createElement('h2');
  const siteAddress=String(g.SiteAddress??g.siteAddress??'').trim();
  const siteName=g.Site||'Site unavailable';
  const makeSiteLink=()=>{
   const link=document.createElement('a');
   link.href=googleMapsSearchURL(siteAddress);
   link.target='_blank';link.rel='noopener noreferrer';link.textContent=siteName;
   return link;
  };
  title.append(siteAddress?makeSiteLink():siteName);
  const schedule=document.createElement('p');
  schedule.textContent=[g.Date,g.Time].filter(Boolean).join(' · ');
  const count=Number(g.NumOfGames??g.numOfGames??0);
  const meta=document.createElement('p');
  meta.textContent=`${g.Association} · ${count} ${count===1?'game':'games'}`;
  info.append(title,schedule,meta);head.append(info);
  const details=document.createElement('div');
  details.className='game-details';details.hidden=true;
  details.id=`game-details-${$('games').childElementCount}`;
  const detailsToggle=document.createElement('button');
  detailsToggle.type='button';
  detailsToggle.className='game-details-toggle';
  detailsToggle.textContent='Game details';
  detailsToggle.setAttribute('aria-expanded','false');
  detailsToggle.setAttribute('aria-controls',details.id);
  detailsToggle.onclick=()=>{
   details.hidden=!details.hidden;
   detailsToggle.setAttribute('aria-expanded',String(!details.hidden));
  };
  card.append(head,details);
  const matchup=document.createElement('h3');
  matchup.textContent=`${g.Home||'—'} vs ${g.Visitor||'—'}`;
  details.append(matchup);
  const data=document.createElement('div');
  data.className='game-detail-meta';
  const siteLine=document.createElement('span');
  siteLine.append(g.Field||'—');
  if(siteAddress)siteLine.append(' · ',makeSiteLink());
  const classification=document.createElement('span');
  classification.textContent=[g.Sport,g.Level].filter(Boolean).join(' · ');
  const earnings=document.createElement('strong');
  earnings.textContent=currency(assignmentEarnings(g));
  const taxYear=document.createElement('span');
  taxYear.textContent=g.TaxYear?`Tax year ${g.TaxYear}`:'';
  const gameId=document.createElement('span');
  gameId.textContent=`Game ${g.GameId}`;
  data.append(classification,earnings,siteLine,taxYear,gameId);
  details.append(data);
  if(g.Notes){
   const notes=document.createElement('p');
   notes.textContent=g.Notes;details.append(notes);
  }

  const crew=orderedOfficials(g);
  const officialHeading=document.createElement('h2');
  officialHeading.textContent='Officials';
  details.append(officialHeading);
  for(const official of crew){
   const el=document.createElement('p');
   const contact=findContact(official);
   el.textContent=`${official.title||''}: ${official.name||contact?.name||'Unassigned'}`;
   appendContactActions(el,contact,g,isSignedInOfficial(official));
   if(canWrite&&emailOfficialIds.has(String(official.officialId))){
    const emailAction=document.createElement('span');emailAction.className='contact-actions';
    addGameEmail(emailAction,g,'official',`Email ${official.name||contact?.name||'official'}`,String(official.officialId));
    el.append(emailAction);
   }
   details.append(el);
  }
  if(g.ECO&&!crew.some(official=>String(official.title).toUpperCase()==='ECO')){
   const ecoLine=document.createElement('p');
   ecoLine.textContent=`ECO: ${g.ECO}`;
   details.append(ecoLine);
  }

  const assigned=crew.filter(official=>official.officialId&&String(official.title).trim().toUpperCase()!=='ECO');
  if(assigned.length){
   const {recipients}=textRecipientsFromContacts(assigned,findContact);
   const actions=document.createElement('span');
   actions.className='contact-actions';
   if(recipients.length>=minimumGroupTextRecipients){
    const groupText=document.createElement('button');
    groupText.type='button';
    groupText.title='Group text officials';
    groupText.setAttribute('aria-label',groupText.title);
    groupText.innerHTML='<span aria-hidden="true">💬</span> Group text';
    groupText.onclick=()=>officialText.open(g,assigned);
    actions.append(groupText);
   }
   const assignedEmailIds=new Set(assigned
    .map(official=>String(official.officialId))
    .filter(id=>emailOfficialIds.has(id)));
   if(assignedEmailIds.size>=2){
    addGameEmail(actions,g,'officials','Group email','',new Set(assigned.map(official=>String(official.officialId))));
   }
   if(actions.childElementCount){actions.classList.add('game-group-actions');officialHeading.after(actions);}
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
   details.append(assignorLine);
  }

  gameActions.decorate(card,g,detailsToggle,details);
  $('games').append(card);
 }

 $('signin').hidden=true;
 $('overview-page').hidden=activePage!=='overview';
 $('games-page').hidden=activePage!=='games';
 $('navigation').hidden=false;
 $('logout').hidden=false;
 announcements.start();
 message(activePage==='games'&&!games.length?'No games match these filters.':'');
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
   registerReminders();
   // Setting the default preserves a reply address the user has edited.
   contactEmail.defaultValue=access.data?.contactEmail??'';
  }
  const catalog=await loadCatalog();
  if(current!==generation)return;
  gameFilters.updateCatalog(catalog);
  let officialDirectoryFailed=false;
  const [officials,selfId]=await Promise.all([
   refreshOfficialFilter(current).catch(()=>{officialDirectoryFailed=true;return [];}),
   resolveSignedInOfficial(access.status===200?access.data?.contactEmail:'')
  ]);
  if(current!==generation)return;
  signedInOfficialId=selfId;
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
   showPendingCounts();
   renderUpcoming();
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
   await clearReminders(true);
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
 const {begindate,enddate}=$('filters').elements;
 if(!begindate.value||!enddate.value||begindate.value<=enddate.value)setGameFilterPanel(false);
 load();
};
$('clear-game-filters').onclick=()=>{
 resetGameFilters();
 load();
};

$('logout').onclick=async()=>{
 if (busy || authBusy) return;
 authBusy=true;
 updateControls();
 clearDashboard();
 message('Signing out…');
 try {
  await clearReminders(true);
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
   clearReminders();
   clearDashboard();
   message('Sign in with your current password.');
   updateControls();
  };
  await App.addListener('resume',()=>{if(!$('navigation').hidden&&!authBusy&&!busy)registerReminders();});
  await App.addListener('appUrlOpen',event=>showSignIn(event.url));
  const launch=await App.getLaunchUrl();
  showSignIn(launch?.url);
 }
 await load();
}

if(Capacitor.isNativePlatform())restoreNativeSession().catch(()=>load());
