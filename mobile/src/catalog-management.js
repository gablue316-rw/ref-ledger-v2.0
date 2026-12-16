import {officialAssociationPicker} from "./official-associations.js";
import {apiRequest} from './auth.js';
import {config} from './config.js';
import {responseError} from './game-data.js';
import {googleMapsSearchURL} from './data.js';
import {registryTable,registryActions,registryAction} from './registry-table.js';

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
 let associationsById=new Map();
 const associationCodes=record=>(record.associationIds??[]).map(id=>associationsById.get(id)).filter(Boolean);
 const url=(action,item)=>{const target=new URL(`/api/mobile/catalog/${action}/${type}`,config.apiBase);if(item)target.searchParams.set('id',id(type,item));return target.href;};
 const message=element('p');message.className='mobile-message';message.setAttribute('role','status');
 const actions=element('div');actions.className='page-actions';
 const add=element('button',`Add ${definition.title.toLowerCase()}`);add.type='button';
 const refresh=element('button','Refresh');refresh.type='button';refresh.className='secondary';
 const list=element('div');
 const search=element('input');
 const plural={official:'officials',association:'associations',site:'sites'}[type];
 actions.append(add,refresh);root.append(actions);
 const searchLabel=element('label',`Search ${plural}`);
 search.type='search';search.name=`${type}-search`;
 if(type==='official')search.placeholder='Name, association, phone or email';
 searchLabel.append(search);root.append(searchLabel);
 const addressFilters=element('details');
 addressFilters.className='registry-address-filters';
 addressFilters.append(element('summary','Address filters'));
 if(type==='site')root.append(addressFilters);
 const siteFilters=type==='site'?['street','city','state','zip'].map(key=>{
  const label=element('label',key==='zip'?'Filter by ZIP':`Filter by ${key[0].toUpperCase()+key.slice(1)}`);
  const input=element('input');input.type='search';input.name=`site-filter-${key}`;
  label.append(input);addressFilters.append(label);return [key,input];
 }):[];
 root.append(message,list);
 const controls=()=>{add.hidden=!canWrite;add.disabled=busy;refresh.disabled=busy;};
 const setMessage=(text,error=false)=>{message.textContent=text;message.className=`mobile-message${error?' mobile-error':''}`;};
 const render=()=>{
  list.replaceChildren();
  const terms=search.value.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
  const filters=Object.fromEntries(siteFilters.map(([key,input])=>[key,input.value.trim().toLocaleLowerCase()]));
  const matches=records.filter(record=>{
   const searchText=(
    type==='official'?[name(type,record),record.phone,record.email,...associationCodes(record)]
    :type==='association'?[record.id,record.name,record.contact,record.phone,record.email,...(record.assignorContacts??[]).flatMap(item=>[item.name,item.phone,item.email])]
    :[record.name,record.contact,record.phone,record.email,record.address,record.street,record.city,record.state,record.zip]
   ).join(' ').toLocaleLowerCase();
   return terms.every(term=>searchText.includes(term))&&
    siteFilters.every(([key])=>!filters[key]||String(key==='street'?(record.street||record.address):record[key]??'').toLocaleLowerCase().includes(filters[key]));
  });
  if((terms.length||siteFilters.some(([key])=>filters[key]))&&records.length&&!matches.length){
   const empty=element('p',`No ${plural} match your search.`);
   empty.setAttribute('role','status');list.append(empty);
  }
  if(!matches.length)return;
  const {table,body}=registryTable(`${definition.title} registry`,canWrite?['Actions',definition.title]:[definition.title]);
  for(const record of matches){
   const row=element('tr'),entry=element('td');
   entry.className='registry-entry';
   const displayName=name(type,record);
   const heading=element('h3',displayName);
   entry.append(heading);
   if(type==='association'&&record.id!==record.name){
    const code=element('span',record.id);code.className='registry-tag';entry.append(code);
   }
   if(type==='site'){
    const locality=[record.city,[record.state,record.zip].filter(Boolean).join(' ')].filter(Boolean).join(', ');
    const address=record.street?[record.street,locality].filter(Boolean).join(', '):record.address||locality;
    if(address)entry.append(element('p',address));
    if(record.street&&record.city&&record.state){
     const link=element('a',displayName);
     link.href=googleMapsSearchURL(address);link.target='_blank';link.rel='noopener noreferrer';
     heading.replaceChildren(link);
    }
   }
   for(const value of [record.contact,record.phone,record.email])if(value)entry.append(element('p',value));
   if(type==='official'){
    for(const code of associationCodes(record)){
     const chip=element('span',code);chip.className='registry-tag';entry.append(chip);
    }
   }
   if(type==='association'&&record.assignorContacts?.length){
    const details=element('details');details.className='registry-assignors';
    const count=record.assignorContacts.length;
    details.append(element('summary',`${count} ${count===1?'assignor':'assignors'}`));
    const assignors=element('ul');
    for(const person of record.assignorContacts){
     assignors.append(element('li',[person.name,person.phone,person.email].filter(Boolean).join(' · ')));
    }
    details.append(assignors);entry.append(details);
   }
   if(canWrite){
    const {cell,actions}=registryActions();
    const edit=registryAction('Edit',displayName,()=>openForm(record));
    const remove=registryAction('Delete',displayName,()=>removeRecord(record));
    edit.disabled=remove.disabled=busy;
    actions.append(edit,remove);row.append(cell);
   }
   row.append(entry);body.append(row);
  }
  list.append(table);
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
   if(type==='official'&&loadAssociations&&records.some(record=>record.associationIds?.length)){
    const associations=await loadAssociations().catch(()=>[]);
    if(current!==generation)return;
    associationsById=new Map(associations.filter(item=>item.objectId).map(item=>[item.objectId,item.id]));
   }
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
  dialog=element('dialog');dialog.className=`catalog-editor compact-editor ${type}-editor`;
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
  const assignorContacts=type==='association'?(record?.assignorContacts??[]).map(entry=>({...entry})):null;
  let editingAssignor=false;
  const error=element('p');error.className='catalog-error';error.setAttribute('role','alert');
  const buttons=element('div');buttons.className='catalog-actions';
  const cancel=element('button','Cancel');cancel.type='button';cancel.className='secondary';
  const save=element('button','Save');save.type='submit';
  buttons.append(cancel,save);
  if(assignorContacts){
   const group=element('fieldset');group.className='association-assignors';
   const toolbar=element('div');toolbar.className='association-assignor-toolbar';
   const add=element('button','Add assignor');add.type='button';
   const list=element('div'), fields=element('dialog');
   fields.className='association-assignor-fields';
   fields.addEventListener('cancel',event=>{
    event.preventDefault();event.stopPropagation();finishAssignor();
   });
   const {table,body}=registryTable('Assignors',['Actions','Assignor']);

   function renderAssignors(){
    body.replaceChildren();
    for(const [index,entry] of assignorContacts.entries()){
     const row=element('tr'),item=element('td');item.className='registry-entry';
     item.append(element('strong',entry.name));
     for(const value of [entry.phone,entry.email])if(value)item.append(element('p',value));
     const {cell,actions}=registryActions();
     const edit=registryAction('Edit',entry.name,()=>editAssignor(index));
     const remove=registryAction('Delete',entry.name,()=>{
      if(!confirm(`Remove ${entry.name} from this association?`))return;
      assignorContacts.splice(index,1);renderAssignors();add.focus();
     });
     edit.disabled=remove.disabled=editingAssignor;
     actions.append(edit,remove);row.append(cell,item);body.append(row);
    }
    list.replaceChildren(assignorContacts.length?table:element('p','No assignors added.'));
   }

   function finishAssignor(){
    editingAssignor=false;save.disabled=false;add.disabled=false;
    fields.close();fields.replaceChildren();renderAssignors();add.focus();
   }

   function editAssignor(index){
    const existing=assignorContacts[index];
    editingAssignor=true;save.disabled=true;add.disabled=true;renderAssignors();
    fields.replaceChildren(element('h3',existing?'Edit assignor':'Add assignor'));
    const inputs={};
    for(const [key,labelText,inputType,maxLength] of [['name','Assignor name','text',100],['phone','Phone (optional)','tel',50],['email','Email (optional)','email',254]]){
     const label=element('label',labelText),input=element('input');
     input.type=inputType;input.maxLength=maxLength;input.required=key==='name';input.value=existing?.[key]??'';
     label.append(input);fields.append(label);inputs[key]=input;
    }
    const discard=element('button','Cancel assignor');discard.type='button';discard.className='secondary';
    discard.onclick=finishAssignor;
    const keep=element('button','Save assignor');keep.type='button';
    keep.onclick=()=>{
     inputs.name.value=inputs.name.value.trim();
     if(!inputs.name.reportValidity()||!inputs.email.reportValidity())return;
     const value={...existing,...Object.fromEntries(Object.entries(inputs).map(([key,input])=>[key,input.value.trim()]))};
     if(existing)assignorContacts[index]=value;else assignorContacts.push(value);
     finishAssignor();
    };
    const actions=element('div');actions.className='catalog-actions';actions.append(discard,keep);
    fields.append(actions);fields.showModal();inputs.name.focus();
   }

   add.onclick=()=>editAssignor(assignorContacts.length);
   toolbar.append(add);
   group.append(element('legend','Assignors'),toolbar,list,fields);form.append(group);
   renderAssignors();
  }
  form.append(error,buttons);dialog.append(form);document.body.append(dialog);
  let saving=false;
  const close=()=>{if(saving)return;editor.close();editor.remove();if(dialog===editor)dialog=null;};
  cancel.onclick=close;dialog.addEventListener('cancel',event=>{event.preventDefault();close();});
  form.onsubmit=async event=>{
   event.preventDefault();if(saving||editingAssignor||!form.reportValidity())return;
   const values=Object.fromEntries([...new FormData(form)].map(([key,value])=>[key,value.trim()]));
   for(const [key,label,required] of definition.fields)if(required&&!values[key]){error.textContent=`${label} is required.`;return;}
   if(type==='official'&&loadAssociations&&!associationPicker)return;
   if(associationPicker)values.associationIds=associationPicker.values();
   if(assignorContacts)values.assignorContacts=assignorContacts;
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
 search.oninput=render;
 add.onclick=()=>openForm(null);refresh.onclick=load;
 return {load,openCreate:(prefill,onSaved)=>openForm(null,prefill,onSaved),setCanWrite(value){canWrite=value;controls();render();},clear(){++generation;busy=false;canWrite=false;records=[];associationsById.clear();search.value='';siteFilters.forEach(([,input])=>input.value='');refresh.textContent='Refresh';if(dialog){dialog.close();dialog.remove();dialog=null;}list.replaceChildren();setMessage('');controls();}};
}
