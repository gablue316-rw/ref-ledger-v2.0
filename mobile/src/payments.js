import {apiRequest,apiGet} from './auth.js';
import {config} from './config.js';
import {assignmentEarnings} from './data.js';
import {responseError} from './game-data.js';
import {registryTable,registryActions,registryAction} from './registry-table.js';

const element=(tag,text)=>{const node=document.createElement(tag);if(text!==undefined)node.textContent=text;return node;};
const gameId=game=>String(game.GameId??game.gameId);
const gameAssociation=game=>String(game.Association??game.association??'');
const isCompleted=game=>String(game.Status??game.status).toLowerCase()==='completed';
const valueOf=(record,...names)=>{
 for(const name of names)if(record?.[name]!==undefined&&record[name]!==null)return record[name];
 return '';
};
const textError=response=>Array.isArray(response.data?.errors)?response.data.errors.join('\n'):responseError(response);
const money=value=>new Intl.NumberFormat('en-US',{style:'currency',currency:'USD'}).format(Number(value)||0);
const taxYearValid=value=>/^[1-9][0-9]{3}$/.test(String(value));
const gameIdsValid=value=>/^\s*\d+(?:\s*-\s*\d+)?(?:\s*,\s*\d+(?:\s*-\s*\d+)?)*\s*$/.test(value);
const localDate=()=>{const now=new Date();return `${now.getFullYear()}-${String(now.getMonth()+1).padStart(2,'0')}-${String(now.getDate()).padStart(2,'0')}`;};
function normalizedGameIds(value){
 const source=Array.isArray(value)?value:[value];
 const ids=[];
 for(const part of source.flatMap(item=>String(item??'').split(/[;,]/))){
  const text=part.trim();
  if(!text)continue;
  const range=/^(\d+)\s*[-–—]\s*(\d+)$/.exec(text);
  if(!range){ids.push(Number(text));continue;}
  const first=Number(range[1]),last=Number(range[2]),step=first<=last?1:-1;
  if(Math.abs(last-first)+1>10000)throw new Error('The payment contains too many game IDs to display on this device.');
  for(let id=first;id!==last+step;id+=step)ids.push(id);
 }
 return ids.filter(Number.isSafeInteger);
}

const paymentDeductionTypes = ['Camp Fees', 'Association Dues', 'Equipment'];

function populatePaymentDeductionTypes(select, savedType = '', placeholder = 'Select type when deduction is positive') {
 select.replaceChildren(new Option(placeholder, ''));
 for (const type of paymentDeductionTypes) select.add(new Option(type, type));
 if (savedType && !paymentDeductionTypes.includes(savedType)) {
  const legacyOption = new Option(savedType + ' (saved on this payment)', savedType);
  legacyOption.disabled = true;
  select.add(legacyOption);
 }
 select.value = savedType;
}

export function createPayments(root){
 root.innerHTML=`
  <div class="page-actions payment-toolbar">
   <button type="button" id="mobile-payment-add">Add payment</button>
   <button type="button" id="mobile-payment-search" class="secondary">Search payments</button>
  </div>
  <dialog id="mobile-payment-add-dialog" class="mobile-dialog payment-dialog" aria-labelledby="payment-add-title">
   <h3 id="payment-add-title">Add payment</h3>
   <p>Only completed games are available. Game earnings are allocated by the server; a payment must equal selected-game earnings minus any deduction.</p>
   <form id="mobile-payment-form" class="mobile-page-form">
    <div class="wide payment-fields">
     <label>Payment ID<input name="paymentId" required maxlength="100"></label>
     <label>Association<select name="association" id="mobile-payment-association" required><option value="">Select association</option></select></label>
     <label>Payment date<input name="date" id="mobile-payment-date" type="date" required></label>
     <label>Tax Year<input name="taxYear" id="mobile-payment-tax-year" inputmode="numeric" maxlength="4" required></label>
     <label>Deduction amount<input name="deductionAmount" id="mobile-payment-deduction" type="number" min="0" step="0.01" value="0.00"></label>
     <label>Deduction type<select name="deductionType" id="mobile-payment-deduction-type"><option value="">Select type</option></select></label>
     <label>Payment amount<input name="amount" id="mobile-payment-amount" type="number" min="0" step="0.01" required></label>
     <p class="payment-expected">Expected deposit <strong id="mobile-payment-expected">$0.00</strong></p>
    </div>
    <section class="wide">
     <div class="payment-picker-toolbar"><strong>Completed games</strong><button type="button" id="mobile-payment-select-all" class="secondary">Select all</button></div>
     <p id="mobile-payment-games-message" class="mobile-message" role="status"></p>
     <div id="mobile-payment-games"></div>
    </section>
    <div class="mobile-actions wide"><button type="submit" id="mobile-payment-save">Record payment</button><button type="button" id="mobile-payment-add-cancel" class="secondary">Cancel</button></div>
   </form>
  </dialog>
  <dialog id="mobile-payment-search-dialog" class="mobile-dialog payment-dialog" aria-labelledby="payment-search-title">
   <h3 id="payment-search-title">Search payments</h3>
   <form id="mobile-payment-filter" class="mobile-page-form">
    <label>Payment ID<input name="paymentId"></label>
    <label>Payment date<input name="date" type="date"></label>
    <label>Tax Year<input name="taxYear" inputmode="numeric" maxlength="4" placeholder="All years"></label>
    <label>Association<select name="association"><option value="">All associations</option></select></label>
    <label>Amount<input name="amount" type="number" min="0" step="0.01"></label>
    <label>Game IDs<input name="gameIdFilter" placeholder="1,2,3-5"></label>
    <div class="mobile-actions wide"><button type="submit">Search payments</button><button type="reset" class="secondary">Clear filters</button><button type="button" id="mobile-payment-search-cancel" class="secondary">Close</button></div>
    <p id="mobile-payment-search-message" class="mobile-message mobile-error wide" role="alert"></p>
   </form>
  </dialog>
  <section class="payment-history-panel">
   <dl class="totals payment-totals" aria-label="Payment totals">
    <div><dt>Payments</dt><dd id="payment-total-count">—</dd></div>
    <div><dt>Linked games</dt><dd id="payment-total-games">—</dd></div>
    <div><dt>Total paid</dt><dd id="payment-total-amount">—</dd></div>
   </dl>
   <h3>Payment history</h3>
   <p id="mobile-payment-history-message" class="mobile-message" role="status" aria-live="polite"></p>
   <div id="mobile-payment-history"></div>
  </section>
  <dialog id="mobile-payment-edit-dialog" class="mobile-dialog">
   <form id="mobile-payment-edit-form">
    <h3 class="wide">Edit payment</h3>
    <label>Payment ID<input name="paymentId" readonly></label>
    <label>Association<input name="association" readonly></label>
    <label>Payment date<input name="date" type="date" required></label>
    <label>Tax Year<input name="taxYear" inputmode="numeric" maxlength="4" required></label>
    <label>Payment amount<input name="amount" type="number" min="0" step="0.01" required></label>
    <label>Deduction amount<input name="deductionAmount" type="number" min="0" step="0.01" required></label>
    <label>Deduction type<select name="deductionType"><option value="">Select type when deduction is positive</option></select></label>
    <label>Game IDs<input name="gameIds" required></label>
    <p id="mobile-payment-edit-message" class="mobile-message mobile-error wide" role="alert"></p>
    <div class="mobile-actions wide"><button type="submit">Save payment</button><button type="button" id="mobile-payment-edit-cancel" class="secondary">Cancel</button></div>
   </form>
  </dialog>`;

 const message=root.querySelector('#mobile-payment-history-message');
 const gameMessage=root.querySelector('#mobile-payment-games-message');
 const gameList=root.querySelector('#mobile-payment-games');
 const form=root.querySelector('#mobile-payment-form');
 const filterForm=root.querySelector('#mobile-payment-filter');
 const addDialog=root.querySelector('#mobile-payment-add-dialog');
 const searchDialog=root.querySelector('#mobile-payment-search-dialog');
 const searchMessage=root.querySelector('#mobile-payment-search-message');
 const associationInput=form.elements.namedItem('association');
 const selectAll=root.querySelector('#mobile-payment-select-all');
 const editDialog=root.querySelector('#mobile-payment-edit-dialog');
 const editForm=root.querySelector('#mobile-payment-edit-form');
 const editMessage=root.querySelector('#mobile-payment-edit-message');
 let canWrite=false,busy=false,recording=false,searching=false,games=[],initialized=false;
 let historyGeneration=0;
 let editVersion='',editOriginalAssociation='';
 const url=path=>new URL(path,config.apiBase).href;
 const setMessage=(element,text,type='')=>{element.textContent=text;element.className=`mobile-message${type?` mobile-${type}`:''}`;};
 const eligibleGames=()=>games.filter(game=>isCompleted(game)&&gameAssociation(game)&&
  (!associationInput.value||gameAssociation(game)===associationInput.value));
 const getSelectedGames=()=>{
  if(!associationInput.value)return [];
  const ids=new Set([...gameList.querySelectorAll('input[type=checkbox]:checked')].map(input=>input.value));
  return eligibleGames().filter(game=>ids.has(gameId(game)));
 };

 function updateExpected(){
  const selected=getSelectedGames();
  const cents=selected.reduce((sum,game)=>sum+Math.round(assignmentEarnings(game)*100),0);
  const deductionCents=Math.round((Number(form.elements.namedItem('deductionAmount').value)||0)*100);
  const expected=(cents-deductionCents)/100;
  root.querySelector('#mobile-payment-expected').textContent=money(expected);
  form.elements.namedItem('amount').value=expected>=0?expected.toFixed(2):'';
  root.querySelector('#mobile-payment-save').disabled=!canWrite||busy||recording||!selected.length||expected<0;
  if(associationInput.value){
   setMessage(gameMessage,eligibleGames().length?`${selected.length} selected · ${associationInput.value}`:'No completed games are available for this association.');
  }
 }
 function renderEligibleGames(initialSelection=''){
  gameList.replaceChildren();
  const eligible=eligibleGames();
  if(eligible.length){
   const {table,body}=registryTable('Completed games available for payment',['Select','Game','Amount']);
   table.classList.add('payment-game-picker');
   for(const game of eligible){
    const row=element('tr'),pick=element('td'),entry=element('td');
    entry.className='registry-entry';
    const checkbox=element('input');checkbox.type='checkbox';checkbox.value=gameId(game);checkbox.disabled=!canWrite||busy||recording;
    checkbox.checked=checkbox.value===initialSelection;
    checkbox.setAttribute('aria-label',`Select game ${gameId(game)} for ${gameAssociation(game)}`);
    checkbox.onchange=()=>{
     if(checkbox.checked&&!associationInput.value){
      const association=gameAssociation(game);
      if(![...associationInput.options].some(option=>option.value===association))return;
      associationInput.value=association;
      renderEligibleGames(gameId(game));
      [...gameList.querySelectorAll('input')].find(input=>input.value===gameId(game))?.focus();
     }else updateExpected();
    };
    pick.className='payment-pick-cell';pick.append(checkbox);
    entry.append(element('h3',game.Site||game.site||'Site unavailable'),
     element('p',`${gameAssociation(game)} · ${game.Date||game.date||'—'} · Game ${gameId(game)}`));
    const amount=element('td',money(assignmentEarnings(game)));amount.className='registry-money';
    row.append(pick,entry,amount);body.append(row);
   }
   gameList.append(table);
  }
  if(!associationInput.value){
   setMessage(gameMessage,eligible.length?'Choose an association or select a game. Select all requires one association.':'No completed games are available.');
  }
  selectAll.disabled=!canWrite||busy||recording||!associationInput.value||!eligible.length;
  updateExpected();
 }
 selectAll.onclick=()=>{
  if(!associationInput.value||!canWrite||busy||recording)return;
  for(const checkbox of gameList.querySelectorAll('input[type=checkbox]'))checkbox.checked=true;
  updateExpected();
 };
 function addOptions(select,values,placeholder){
  const selected=select.value;
  select.replaceChildren(new Option(placeholder,''));
  for(const value of [...new Set(values.filter(Boolean))].sort((a,b)=>a.localeCompare(b)))select.add(new Option(value,value));
  if(selected&&[...select.options].some(option=>option.value===selected))select.value=selected;
 }
 function showPaymentTotals(count='—',games='—',amount='—'){
  root.querySelector('#payment-total-count').textContent=count;
  root.querySelector('#payment-total-games').textContent=games;
  root.querySelector('#payment-total-amount').textContent=amount;
 }
 function renderPayments(records){
  const target=root.querySelector('#mobile-payment-history');target.replaceChildren();
  if(!records.length){showPaymentTotals(0,0,money(0));setMessage(message,'No payments match these filters.');return;}
  const {table,body}=registryTable('Payment history',canWrite?['Actions','Payment','Amount']:['Payment','Amount']);
  let cents=0,gameCount=0;
  records.forEach((payment,index)=>{
   const id=String(valueOf(payment,'PaymentId','PaymentID','paymentId','paymentid'));
   const association=String(valueOf(payment,'Association','association'));
   const date=String(valueOf(payment,'PaymentDate','paymentDate','Date','date'));
   const year=valueOf(payment,'TaxYear','taxYear','Taxyear');
   const amount=Number(valueOf(payment,'PaymentAmt','paymentAmt','Amount','amount'))||0;
   const deduction=Number(valueOf(payment,'DeductionAmount','deductionAmount'))||0;
   const deductionType=valueOf(payment,'DeductionType','deductionType');
   const gameIds=valueOf(payment,'GameIds','GameIDs','gameIds','gameids');
   const ids=(Array.isArray(gameIds)?gameIds:[gameIds]).flatMap(value=>String(value??'').split(/[;,]/)).map(value=>value.trim()).filter(Boolean);
   const linked=ids.reduce((count,id)=>{
    const range=/^(\d+)\s*[-–—]\s*(\d+)$/.exec(id);
    return count+(range?Math.abs(Number(range[2])-Number(range[1]))+1:1);
   },0);
   cents+=Math.round(amount*100);gameCount+=linked;
   const row=element('tr'),entry=element('td');entry.className='registry-entry';
   entry.append(element('h3',`Payment ${id}`),element('p',[association,date,year&&`Tax year ${year}`].filter(Boolean).join(' · ')));
   if(deduction||deductionType){
    const detail=element('p',[deductionType,`${money(deduction)} deduction`].filter(Boolean).join(' · '));
    detail.className='payment-deduction';entry.append(detail);
   }
   if(linked){
    const details=element('details');details.className='payment-linked-games';
    details.append(element('summary',`View games (${linked})`),element('p',`Game IDs: ${ids.join(', ')}`));
    details.ontoggle=()=>{
     if(details.open&&!details.dataset.requested){
      details.dataset.requested='true';
      loadPaymentGames(association,gameIds,details);
     }
    };
    entry.append(details);
   }
   if(canWrite){
    const {cell,actions}=registryActions();
    const edit=registryAction('Edit',`payment ${id}`,()=>openEdit(payment,index));
    const remove=registryAction('Delete',`payment ${id}`,()=>deletePayment(payment,id,association));
    actions.append(edit,remove);row.append(cell);
   }
   const value=element('td',money(amount));value.className='registry-money';
   row.append(entry,value);body.append(row);
  });
  target.append(table);
  showPaymentTotals(records.length,gameCount,money(cents/100));
  setMessage(message,'');
 }
 async function loadPaymentGames(association,rawGameIds,card){
  card.querySelector('.payment-game-details')?.remove();
  let gameIds;
  try{gameIds=new Set(normalizedGameIds(rawGameIds));}
  catch(error){setMessage(message,error.message||'Unable to display payment games.','error');return;}
  if(!gameIds.size){setMessage(message,'The payment does not contain any game IDs.','error');return;}
  const params=new URLSearchParams({status:'Paid',association});
  const details=document.createElement('div');details.className='payment-game-details';
  const status=document.createElement('p');status.className='mobile-message';status.textContent='Loading associated games…';details.append(status);card.append(details);
  try{
   const response=await apiGet(`${url('/api/mobile/dashboard')}?${params}`);
   let available=[];
   if(response.status===200&&Array.isArray(response.data))available=response.data;
   else if(!(response.status===404&&response.data?.message==='No games were found matching your search criteria.'))throw new Error(responseError(response));
   const normalizedAssociation=association.trim().toLowerCase();
   const matches=available.filter(game=>gameIds.has(Number(game.GameId??game.gameId))&&String(game.Association??game.association??'').trim().toLowerCase()===normalizedAssociation);
   status.textContent=matches.length
    ?`${matches.length} of ${gameIds.size} associated game(s) loaded.${matches.length<gameIds.size?' Some recorded games could not be loaded.':''}`
    :`No associated paid games could be loaded. ${gameIds.size} game ID(s) were recorded.`;
   for(const game of matches){
    const item=document.createElement('div');item.className='payment-linked-game';
    const heading=document.createElement('h4');heading.textContent=`${game.Date||game.date||'—'} · Game ${game.GameId??game.gameId}`;item.append(heading);
    const detail=document.createElement('p');
    const count=Number(game.NumOfGames??game.numOfGames??0);
    detail.textContent=`${game.Status||game.status||'—'} · ${game.Sport||game.sport||'—'} · ${game.Level||game.level||'—'} · ${game.Site||game.site||'—'} · ${Number.isFinite(count)?`${count} ${count===1?'game':'games'}`:'Game count unavailable'} · ${money(assignmentEarnings(game))}`;
    item.append(detail);details.append(item);
   }
  }catch(error){delete card.dataset.requested;status.textContent=error.message||'Unable to load payment games.';status.classList.add('mobile-error');}
 }
 function openEdit(payment,index){
  const id=String(valueOf(payment,'PaymentId','PaymentID','paymentId','paymentid'));
  editVersion=String(payment.version??payment.Version??'');
  editOriginalAssociation=String(valueOf(payment,'Association','association'));
  const dateValue=String(valueOf(payment,'PaymentDate','paymentDate','Date','date'));
  const match=dateValue.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})$/);
  const date=/^\d{4}-\d{2}-\d{2}$/.test(dateValue)?dateValue:match?`${match[3]}-${match[1].padStart(2,'0')}-${match[2].padStart(2,'0')}`:'';
  editForm.elements.namedItem('paymentId').value=id;
  editForm.elements.namedItem('association').value=editOriginalAssociation;
  editForm.elements.namedItem('date').value=date;
  editForm.elements.namedItem('taxYear').value=String(valueOf(payment,'TaxYear','taxYear','Taxyear'));
  editForm.elements.namedItem('amount').value=String(Number(valueOf(payment,'PaymentAmt','paymentAmt','Amount','amount'))||0);
  editForm.elements.namedItem('deductionAmount').value=String(Number(valueOf(payment,'DeductionAmount','deductionAmount'))||0);
  populatePaymentDeductionTypes(editForm.elements.namedItem('deductionType'), String(valueOf(payment,'DeductionType','deductionType')||''));
  const ids=valueOf(payment,'GameIds','GameIDs','gameIds','gameids');
  editForm.elements.namedItem('gameIds').value=Array.isArray(ids)?ids.join(', '):String(ids||'');
  editForm.dataset.index=String(index);editMessage.textContent='';editDialog.showModal();
 }
 async function loadHistory(data){
  const current=++historyGeneration;
  const params=new URLSearchParams();
  for(const key of ['paymentId','date','taxYear','association','amount','gameIdFilter']){
   const value=String(data.get(key)||'').trim();
   if(value)params.set(key,value);
  }
  const gameFilter=String(data.get('gameIdFilter')||'').trim();
  if(gameFilter&&!gameIdsValid(gameFilter))throw new Error('Enter Game IDs as single IDs, comma-separated IDs, ranges, or a combination such as 1965,1983,1992-1999.');
  const query=params.toString();
  const response=await apiRequest(`${url('/api/mobile/payments')}${query?'?'+query:''}`);
  if(response.status!==200)throw new Error(responseError(response));
  const records=Array.isArray(response.data)?response.data:response.data?.payments??response.data?.Payments;
  if(!Array.isArray(records))throw new Error('The payment registry returned an invalid response.');
  if(current===historyGeneration)renderPayments(records);
 }
 async function load(){
  if(busy||searching)return;
  const filters=new FormData(filterForm);
  busy=true;setMessage(message,'Loading payments…');syncWriteState();
  try{
   const [catalogResponse,gamesResponse]=await Promise.all([
    apiRequest(url('/api/mobile/catalog')),
    apiGet(`${url('/api/mobile/dashboard')}?status=Completed`)
   ]);
   if(catalogResponse.status!==200)throw new Error(responseError(catalogResponse));
   const associations=(catalogResponse.data.associations||[]).map(item=>item.id).filter(Boolean);
   addOptions(form.elements.namedItem('association'),associations,'Select association');
   addOptions(filterForm.elements.namedItem('association'),associations,'All associations');
   const deductionType=form.elements.namedItem('deductionType');
   populatePaymentDeductionTypes(deductionType, deductionType.value, 'Select type');
   if(gamesResponse.status===200&&Array.isArray(gamesResponse.data))games=gamesResponse.data;
   else if(gamesResponse.status===404&&gamesResponse.data?.message==='No games were found matching your search criteria.')games=[];
   else throw new Error(responseError(gamesResponse));
   addOptions(associationInput,[...associations,...games.filter(isCompleted).map(gameAssociation)],'Select association');
   renderEligibleGames();
   await loadHistory(filters);
   initialized=true;
  }catch(error){setMessage(message,error.message||'Unable to load payment data. Retry without leaving the page.','error');}
  finally{busy=false;syncWriteState();}
 }
 function syncWriteState(){
  root.querySelectorAll('#mobile-payment-form input,#mobile-payment-form select').forEach(control=>control.disabled=!canWrite||busy||recording);
  selectAll.disabled=!canWrite||busy||recording||!associationInput.value||!eligibleGames().length;
  root.querySelector('#mobile-payment-save').disabled=!canWrite||busy||recording||!getSelectedGames().length||form.elements.namedItem('amount').value==='';
  root.querySelector('#mobile-payment-add').disabled=!canWrite||busy||recording;
  root.querySelector('#mobile-payment-add-cancel').disabled=recording;
  root.querySelector('#mobile-payment-search').disabled=busy||searching;
  root.querySelectorAll('#mobile-payment-filter input,#mobile-payment-filter select,#mobile-payment-filter button').forEach(control=>control.disabled=busy||searching);
  root.querySelectorAll('#mobile-payment-history .registry-icon').forEach(button=>button.disabled=busy||recording||searching||!canWrite);
  editForm.querySelectorAll('input,select,button[type=submit]').forEach(control=>control.disabled=!canWrite||busy);
  root.querySelector('#mobile-payment-edit-cancel').disabled=busy;
 }
 async function deletePayment(payment,id,association){
  if(!window.confirm(`Permanently delete payment ${id} for ${association}?`))return;
  setMessage(message,`Deleting payment ${id}…`);
  const version=String(payment.version??payment.Version??'');
  const params=new URLSearchParams({paymentId:id,association,version});
  try{
   const response=await apiRequest(`${url('/api/mobile/payments')}?${params}`, 'DELETE');
   if(response.status!==200)throw new Error(responseError(response));
   setMessage(message,`Payment ${id} deleted.`,'success');
   await load();
  }catch(error){setMessage(message,error.message||'Unable to delete payment.','error');}
 }
 form.elements.namedItem('date').value=localDate();
 form.elements.namedItem('taxYear').value=form.elements.namedItem('date').value.slice(0,4);
 form.elements.namedItem('date').addEventListener('change',()=>{
  if(!form.elements.namedItem('taxYear').dataset.overridden)form.elements.namedItem('taxYear').value=form.elements.namedItem('date').value.slice(0,4);
 });
 form.elements.namedItem('taxYear').addEventListener('input',event=>event.target.dataset.overridden=event.target.value?'true':'');
 associationInput.addEventListener('change',()=>renderEligibleGames());
 form.elements.namedItem('deductionAmount').addEventListener('input',updateExpected);
 root.querySelector('#mobile-payment-add').onclick=()=>{renderEligibleGames();addDialog.showModal();};
 root.querySelector('#mobile-payment-add-cancel').onclick=()=>addDialog.close();
 addDialog.addEventListener('cancel',event=>{if(recording)event.preventDefault();});
 root.querySelector('#mobile-payment-search').onclick=()=>{searchMessage.textContent='';searchDialog.showModal();};
 root.querySelector('#mobile-payment-search-cancel').onclick=()=>searchDialog.close();
 searchDialog.addEventListener('cancel',event=>{if(searching)event.preventDefault();});
 async function searchPayments(closeOnSuccess){
  if(busy||searching)return;
  const filters=new FormData(filterForm);
  searching=true;syncWriteState();searchMessage.textContent='';setMessage(message,'Searching payments…');
  try{await loadHistory(filters);if(closeOnSuccess)searchDialog.close();}
  catch(error){
   const text=error.message||'Unable to search payments.';
   searchMessage.textContent=text;setMessage(message,text,'error');
  }finally{searching=false;syncWriteState();}
 }
 filterForm.addEventListener('submit',event=>{event.preventDefault();searchPayments(true);});
 filterForm.addEventListener('reset',()=>setTimeout(()=>{if(initialized&&searchDialog.open)searchPayments(false);},0));
 form.addEventListener('submit',async event=>{
  event.preventDefault();
  if(!canWrite||busy||recording)return;
  const selected=getSelectedGames();
  const association=form.elements.namedItem('association').value;
  const selectedAssociations=new Set(selected.map(game=>String(game.Association??game.association)));
  const amount=Number(form.elements.namedItem('amount').value);
  const deduction=Number(form.elements.namedItem('deductionAmount').value||0);
  const type=form.elements.namedItem('deductionType').value;
  const taxYear=form.elements.namedItem('taxYear').value.trim();
  if(!selected.length){setMessage(gameMessage,'Select at least one completed game before saving the payment.','error');return;}
  if(selectedAssociations.size!==1||!association||association!==[...selectedAssociations][0]){setMessage(gameMessage,'Selected games must all belong to the selected association.','error');return;}
  if(!taxYearValid(taxYear)){setMessage(gameMessage,'Enter a four-digit Tax Year between 1000 and 9999.','error');return;}
  if(!Number.isFinite(amount)||amount<0||!Number.isFinite(deduction)||deduction<0){setMessage(gameMessage,'Enter valid nonnegative payment and deduction amounts.','error');return;}
  if(deduction>0&&!type){setMessage(gameMessage,'Select a deduction type for a positive deduction.','error');return;}
  if(!form.reportValidity())return;
  const payload={date:form.elements.namedItem('date').value,taxYear:Number(taxYear),paymentid:form.elements.namedItem('paymentId').value.trim(),amount,deductionAmount:deduction,deductionType:type,association,gameids:selected.map(game=>Number(game.GameId??game.gameId))};
  if(!payload.paymentid){setMessage(gameMessage,'Enter a Payment ID.','error');return;}
  setMessage(gameMessage,'Saving payment…');
  recording=true;syncWriteState();
  try{
   const response=await apiRequest(url('/api/mobile/payments'),'POST',payload);
   if(response.status!==201||response.data?.totalErrors>0)throw new Error(textError(response));
   form.reset();form.elements.namedItem('date').value=localDate();form.elements.namedItem('taxYear').value=form.elements.namedItem('date').value.slice(0,4);
   form.elements.namedItem('taxYear').dataset.overridden='';
   addDialog.close();
   await load();
   if(!message.textContent)setMessage(message,'Payment recorded. Completed games and payment history have been refreshed.','success');
  }catch(error){setMessage(gameMessage,error.message||'Unable to record payment. Your entries are unchanged; correct them or retry.','error');}
  finally{recording=false;syncWriteState();}
 });
 editForm.elements.namedItem('date').addEventListener('change',event=>{
  if(!editForm.elements.namedItem('taxYear').dataset.overridden)editForm.elements.namedItem('taxYear').value=event.target.value.slice(0,4);
 });
 editForm.elements.namedItem('taxYear').addEventListener('input',event=>event.target.dataset.overridden=event.target.value?'true':'');
 editForm.addEventListener('submit',async event=>{
  event.preventDefault();
  const date=editForm.elements.namedItem('date').value,taxYear=editForm.elements.namedItem('taxYear').value.trim();
  const amount=Number(editForm.elements.namedItem('amount').value),deductionAmount=Number(editForm.elements.namedItem('deductionAmount').value||0);
  const deductionType=editForm.elements.namedItem('deductionType').value,gameText=editForm.elements.namedItem('gameIds').value.trim();
  if(!date||!taxYearValid(taxYear)||!Number.isFinite(amount)||amount<0||!Number.isFinite(deductionAmount)||deductionAmount<0){setMessage(editMessage,'Enter a date and valid nonnegative payment and deduction amounts, and a four-digit tax year.','error');return;}
  if(deductionAmount>0&&!deductionType){setMessage(editMessage,'Select a deduction type for a positive deduction.','error');return;}
  if(!gameIdsValid(gameText)){setMessage(editMessage,'Enter Game IDs as a single ID, comma-separated IDs, ranges, or a combination such as 1965,1983,1992-1999.','error');return;}
  const gameids=[];
  for(const part of gameText.split(',')){
   const [start,end]=part.trim().split('-').map(Number);
   if(end===undefined){gameids.push(start);continue;}
   if(start>end){setMessage(editMessage,'Game ID ranges must be in ascending order.','error');return;}
   if(end-start+1>10000){setMessage(editMessage,'A game ID range cannot exceed 10,000 IDs.','error');return;}
   for(let id=start;id<=end;id++)gameids.push(id);
  }
  setMessage(editMessage,'Saving payment…');editForm.querySelector('button[type=submit]').disabled=true;
  try{
   const response=await apiRequest(url('/api/mobile/payments'),'PUT',{
    version:editVersion,paymentid:editForm.elements.namedItem('paymentId').value,
    originalAssociation:editOriginalAssociation,date,association:editOriginalAssociation,
    amount,taxYear:Number(taxYear),deductionAmount,deductionType,gameids
   });
   if(response.status!==200)throw new Error(responseError(response));
   editDialog.close();setMessage(message,'Payment updated.','success');await load();
  }catch(error){setMessage(editMessage,error.message||'Unable to update payment. Your entries are unchanged; correct them or retry.','error');}
  finally{editForm.querySelector('button[type=submit]').disabled=!canWrite;}
 });
 root.querySelector('#mobile-payment-edit-cancel').addEventListener('click',()=>editDialog.close());
 return {load,setCanWrite(value){canWrite=value;syncWriteState();},clear(){
  ++historyGeneration;games=[];initialized=false;form.reset();filterForm.reset();gameList.replaceChildren();root.querySelector('#mobile-payment-history').replaceChildren();
  form.elements.namedItem('date').value=localDate();form.elements.namedItem('taxYear').value=form.elements.namedItem('date').value.slice(0,4);
  addDialog.close();searchDialog.close();editDialog.close();showPaymentTotals();setMessage(message,'');setMessage(gameMessage,'');
 }};
}
