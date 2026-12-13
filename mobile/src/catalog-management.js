import {officialAssociationPicker} from "./official-associations.js";
import {apiRequest} from './auth.js';
import {config} from './config.js';
import {responseError} from './game-data.js';

const definitions={
 official:{title:'Official',fields:[['firstName','First name',true],['lastName','Last name',true],['phone','Phone'],['email','Email'],['address','Address']],identity:['firstName','lastName']},
 association:{title:'Association',fields:[['id','Association ID',true],['name','Association name'],['contact','Contact name'],['phone','Phone'],['email','Email']],identity:['id']},
 site:{title:'Site',fields:[['name','Site name',true],['contact','Contact name'],['phone','Phone'],['email','Email'],['street','Street'],['city','City'],['state','State'],['zip','ZIP']],identity:['name']}
};
const element=(tag,text)=>{const node=document.createElement(tag);if(text!==undefined)node.textContent=text;return node;};
const name=(type,item)=>type==='official'?`${item.firstName} ${item.lastName}`.trim():item.name||item.id;
const id=(type,item)=>type==='site'?item.name:String(item.id);

async function request(url,method='GET',data){
 const result=await apiRequest(url,method,data);
 if(result.status<200||result.status>=300)throw new Error(responseError(result));
 return result.data;
}

export function createCatalogManagement(type,root,onChanged,send=request,loadAssociations){
 const definition=definitions[type];
 let canWrite=false,busy=false,generation=0,records=[],dialog=null;
 const url=(action,item)=>{const target=new URL(`/api/mobile/catalog/${action}/${type}`,config.apiBase);if(item)target.searchParams.set('id',id(type,item));return target.href;};
 const message=element('p');message.className='mobile-message';message.setAttribute('role','status');
 const actions=element('div');actions.className='page-actions';
 const add=element('button',`Add ${definition.title.toLowerCase()}`);add.type='button';
 const refresh=element('button','Refresh');refresh.type='button';refresh.className='secondary';
 const list=element('div');
 const search=type==='official'?element('input'):null;
 const siteFilters=type==='site'?['street','city','state','zip'].map(key=>{
  const label=element('label',key==='zip'?'Filter by ZIP':`Filter by ${key[0].toUpperCase()+key.slice(1)}`);
  const input=element('input');input.type='search';input.name=`site-filter-${key}`;
  label.append(input);root.append(label);return [key,input];
 }):[];
 actions.append(add,refresh);root.append(actions);
 if(search){
  const label=element('label','Search officials');
  search.type='search';search.name='official-search';search.placeholder='First or last name';
  label.append(search);root.append(label);
 }
 root.append(message,list);
 const controls=()=>{add.hidden=!canWrite;add.disabled=busy;refresh.disabled=busy;};
 const setMessage=(text,error=false)=>{message.textContent=text;message.className=`mobile-message${error?' mobile-error':''}`;};
 const render=()=>{
  list.replaceChildren();
  const terms=search?.value.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean)??[];
  const filters=Object.fromEntries(siteFilters.map(([key,input])=>[key,input.value.trim().toLocaleLowerCase()]));
  const matches=records.filter(record=>{
   const fullName=name(type,record).toLocaleLowerCase();
   return terms.every(term=>fullName.includes(term))&&
    siteFilters.every(([key])=>!filters[key]||String(key==='street'?(record.street||record.address):record[key]??'').toLocaleLowerCase().includes(filters[key]));
  });
  if(terms.length&&records.length&&!matches.length){
   const empty=element('p','No officials match your search.');
   empty.setAttribute('role','status');list.append(empty);
  }
  if(siteFilters.some(([key])=>filters[key])&&records.length&&!matches.length){
   const empty=element('p','No sites match these address filters.');
   empty.setAttribute('role','status');list.append(empty);
  }
  for(const record of matches){
   const card=element('article');card.className='mobile-record';
   card.append(element('h3',name(type,record)));
   if(type==='site'){
    const address=record.street
     ?[record.street,record.city,record.state,record.zip].filter(Boolean).join(', ')
     :record.address||'';
    if(address)card.append(element('p',address));
   }
   if(canWrite){
    const buttons=element('div');buttons.className='mobile-actions';
    const edit=element('button','Edit');edit.type='button';edit.className='secondary';edit.disabled=busy;edit.onclick=()=>openForm(record);
    const remove=element('button','Delete');remove.type='button';remove.className='danger';remove.disabled=busy;remove.onclick=()=>removeRecord(record);
    buttons.append(edit,remove);card.append(buttons);
   }
   list.append(card);
  }
 };
 siteFilters.forEach(([,input])=>input.oninput=render);
 async function load(){
  if(busy||dialog)return;
  const current=++generation;busy=true;controls();list.replaceChildren();setMessage(`Loading ${definition.title.toLowerCase()}s…`);
  try{
   const data=await send(url('records'));
   if(current!==generation)return;
   if(!Array.isArray(data))throw new Error('Unable to read records. Please retry.');
   refresh.textContent='Refresh';records=data.sort((a,b)=>type==='official'
    ?String(a.lastName??'').localeCompare(String(b.lastName??''),undefined,{sensitivity:'base'})||
     String(a.firstName??'').localeCompare(String(b.firstName??''),undefined,{sensitivity:'base'})
    :name(type,a).localeCompare(name(type,b)));
   setMessage(records.length?'':`No ${definition.title.toLowerCase()}s found.`);render();
  }catch(error){if(current===generation){records=[];refresh.textContent='Retry';setMessage(error.message||'Unable to load records. Please retry.',true);}}
  finally{if(current===generation){busy=false;controls();render();}}
 }
 async function changed(){
  const previous=generation;busy=false;
  await load();
  if(generation!==previous+1)return;
  const current=generation;
  try{await onChanged();}catch(error){if(current===generation)setMessage(`Record saved, but game filters could not be refreshed: ${error.message}`,true);}
 }
 async function removeRecord(record){
  if(busy||!canWrite||!confirm(`Delete ${name(type,record)}?`))return;
  const current=generation;
  busy=true;controls();render();setMessage('Deleting…');
  try{await send(url('records',record),'DELETE',{version:record.version});if(current===generation)await changed();}
  catch(error){if(current===generation)setMessage(error.message||'Unable to delete. Please retry.',true);}
  finally{if(canWrite){busy=false;controls();render();}}
 }
 function openForm(record,prefill={},onSaved){
  if(busy||dialog||!canWrite)return;
  dialog=element('dialog');dialog.className='catalog-editor';
  const editor=dialog,current=generation;
  const form=element('form');form.append(element('h2',`${record?'Edit':'Add'} ${definition.title.toLowerCase()}`));
  for(const [key,labelText,required] of definition.fields){
   const label=element('label',labelText),input=element('input');input.name=key;input.type=key==='email'?'email':key==='phone'?'tel':'text';
   input.required=!!required;input.readOnly=!!record&&definition.identity.includes(key);input.value=record?.[key]??prefill[key]??'';
   if(type==='site'&&key==='street')input.maxLength=250;
   if(type==='site'&&key==='city')input.maxLength=100;
   if(type==='site'&&key==='state')input.maxLength=50;
   if(type==='site'&&key==='zip')input.maxLength=20;
   label.append(input);form.append(label);
  }
  let associationPicker;
  let assignorList;
  if(type==='association'){
   const group=element('fieldset');
   group.append(element('legend','Assignors'));
   assignorList=element('div');
   function addAssignor(entry={}){
    const row=element('div');
    const nameLabel=element('label','Assignor name');
    const nameInput=element('input');
    nameInput.required=true;nameInput.maxLength=100;nameInput.value=entry.name??'';
    nameLabel.append(nameInput);
    const phoneLabel=element('label','Phone (optional)');
    const phone=element('input');
    phone.type='tel';phone.maxLength=50;phone.value=entry.phone??'';
    phoneLabel.append(phone);
    const emailLabel=element('label','Email (optional)');
    const email=element('input');
    email.type='email';email.maxLength=254;email.value=entry.email??'';
    emailLabel.append(email);
    const remove=element('button','Remove assignor');remove.type='button';
    remove.onclick=()=>{row.remove();add.focus();};
    row.append(nameLabel,phoneLabel,emailLabel,remove);assignorList.append(row);
    return nameInput;
   }
   const add=element('button','Add assignor');add.type='button';
   add.onclick=()=>addAssignor().focus();
   (record?.assignorContacts??[]).forEach(entry=>addAssignor(entry));
   group.append(assignorList,add);form.append(group);
  }
  const error=element('p');error.className='catalog-error';error.setAttribute('role','alert');
  const buttons=element('div');buttons.className='catalog-actions';
  const cancel=element('button','Cancel');cancel.type='button';cancel.className='secondary';
  const save=element('button','Save');save.type='submit';buttons.append(cancel,save);form.append(error,buttons);dialog.append(form);document.body.append(dialog);
  let saving=false;
  const close=()=>{if(saving)return;editor.close();editor.remove();if(dialog===editor)dialog=null;};
  cancel.onclick=close;dialog.addEventListener('cancel',event=>{event.preventDefault();close();});
  form.onsubmit=async event=>{
   event.preventDefault();if(saving||!form.reportValidity())return;
   const values=Object.fromEntries([...new FormData(form)].map(([key,value])=>[key,value.trim()]));
   for(const [key,label,required] of definition.fields)if(required&&!values[key]){error.textContent=`${label} is required.`;return;}
   if(type==='official'&&loadAssociations&&!associationPicker)return;
   if(associationPicker)values.associationIds=associationPicker.values();
   if(assignorList){
    values.assignorContacts=[...assignorList.children].map(row=>{
     const [name,phone,email]=row.querySelectorAll('input');
     return {name:name.value.trim(),phone:phone.value.trim(),email:email.value.trim()};
    });
   }
   saving=true;busy=true;controls();render();for(const control of form.elements)control.disabled=true;associationPicker?.setDisabled(true);error.textContent='Saving…';
   try{
    await send(url(record?'records':'create',record),record?'PUT':'POST',record?{...values,version:record.version}:values);
    saving=false;if(current!==generation)return;close();await changed();
    if(generation===current+1)onSaved?.(values);
   }catch(saveError){if(current!==generation)return;error.textContent=saveError.message||'Unable to save. Please retry.';saving=false;busy=false;controls();render();for(const control of form.elements)control.disabled=false;associationPicker?.setDisabled(false);}
  };
  dialog.showModal();form.querySelector('input')?.focus();
  if(type==='official'&&loadAssociations){
   save.disabled=true;
   loadAssociations().then(associations=>{
    if(dialog!==editor)return;
    associationPicker=officialAssociationPicker(associations,record?.associationIds||[]);
    form.insertBefore(associationPicker.element,error);save.disabled=false;
   }).catch(loadError=>{if(dialog===editor)error.textContent=loadError.message;});
  }
 }
 if(search)search.oninput=render;
 add.onclick=()=>openForm(null);refresh.onclick=load;
 return {load,openCreate:(prefill,onSaved)=>openForm(null,prefill,onSaved),setCanWrite(value){canWrite=value;controls();render();},clear(){++generation;busy=false;canWrite=false;records=[];if(search)search.value='';siteFilters.forEach(([,input])=>input.value='');refresh.textContent='Refresh';if(dialog){dialog.close();dialog.remove();dialog=null;}list.replaceChildren();setMessage('');controls();}};
}
