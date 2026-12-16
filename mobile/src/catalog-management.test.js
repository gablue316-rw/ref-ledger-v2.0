import test from 'node:test';
import assert from 'node:assert/strict';
import {createCatalogManagement} from './catalog-management.js';

class Node {
 constructor(tag){this.tagName=tag.toUpperCase();this.children=[];this.value='';this.hidden=false;this.disabled=false;}
 append(...nodes){for(const node of nodes){node.parent=this;this.children.push(node);}}
 replaceChildren(...nodes){this.children=[];this.append(...nodes);}
 setAttribute(){}
 addEventListener(){}
 showModal(){this.open=true;}
 close(){this.open=false;}
 focus(){}
 remove(){if(this.parent)this.parent.children=this.parent.children.filter(child=>child!==this);}
 reportValidity(){return true;}
 get elements(){return this.walk().filter(node=>['INPUT','BUTTON'].includes(node.tagName));}
 walk(){return this.children.flatMap(node=>[node,...node.walk()]);}
 querySelector(selector){return this.walk().find(node=>selector==='input'&&node.tagName==='INPUT');}
}
globalThis.document={body:new Node('body'),createElement:tag=>new Node(tag)};
globalThis.FormData=class {constructor(form){this.entries=form.elements.filter(input=>input.tagName==='INPUT'&&!input.disabled).map(input=>[input.name,input.value]);} [Symbol.iterator](){return this.entries[Symbol.iterator]();}};

const button=(node,text)=>node.walk().find(item=>item.tagName==='BUTTON'&&(item.textContent===text||item.title===text));
const form=()=>document.body.walk().find(node=>node.tagName==='FORM');
const input=(node,key)=>node.elements.find(item=>item.name===key);
const submit=async node=>node.onsubmit({preventDefault(){}});

test('officials are displayed by last name then first name on load and refresh',async()=>{
 let rows=[
  {id:1,firstName:'Aaron',lastName:'Zulu'},
  {id:2,firstName:'Zoe',lastName:'adams'},
  {id:3,firstName:'Mary Jane',lastName:'Baker'},
  {id:4,firstName:'amy',lastName:'Adams'}
 ];
 const root=new Node('div'),catalog=createCatalogManagement('official',root,async()=>{},async()=>rows.map(row=>({...row})));
 const names=()=>root.walk().filter(node=>node.tagName==='H3').map(node=>node.textContent);
 await catalog.load();
 assert.deepEqual(names(),['amy Adams','Zoe adams','Mary Jane Baker','Aaron Zulu']);
 rows.push({id:5,firstName:'Ben',lastName:'Adams'});
 await button(root,'Refresh').onclick();
 assert.deepEqual(names(),['amy Adams','Ben Adams','Zoe adams','Mary Jane Baker','Aaron Zulu']);
});

test('official search matches partial names in either order and clears on sign-out',async()=>{
 const rows=[{id:1,firstName:'Mary Jane',lastName:'Baker'},{id:2,firstName:'Zoe',lastName:'Adams'}];
 const root=new Node('div'),catalog=createCatalogManagement('official',root,async()=>{},async()=>rows);
 const names=()=>root.walk().filter(node=>node.tagName==='H3').map(node=>node.textContent);
 const search=input(root,'official-search');
 await catalog.load();
 search.value='  BAK   mary ';search.oninput();
 assert.deepEqual(names(),['Mary Jane Baker']);
 await button(root,'Refresh').onclick();
 assert.deepEqual(names(),['Mary Jane Baker']);
 search.value='Smith';search.oninput();
 assert.deepEqual(names(),[]);
 assert.ok(root.walk().some(node=>node.textContent==='No officials match your search.'));
 search.value='';search.oninput();
 assert.deepEqual(names(),['Zoe Adams','Mary Jane Baker']);
 search.value='Baker';
 catalog.clear();
 assert.equal(search.value,'');
});

test('other catalogs retain their name ordering',async()=>{
 for(const [type,rows,expected] of [
  ['site',[{name:'Zulu'},{name:'Alpha'}],['Alpha','Zulu']],
  ['association',[{id:'Z'},{id:'A'}],['A','Z']]
 ]){
  const root=new Node('div'),catalog=createCatalogManagement(type,root,async()=>{},async()=>rows);
  await catalog.load();
  assert.deepEqual(root.walk().filter(node=>node.tagName==='H3').map(node=>node.textContent),expected);
 }
});

test('site filters combine independently and include legacy address fallback',async()=>{
 const rows=[
  {name:'Alpha',street:'10 Main St',city:'Atlanta',state:'GA',zip:'00501'},
  {name:'Beta',street:'20 Oak Ave',city:'Atlanta',state:'GA',zip:'12345-6789'},
  {name:'Legacy',address:'10 Main St, Atlanta, GA',city:'',state:'',zip:''}
 ];
 const root=new Node('div'),catalog=createCatalogManagement('site',root,async()=>{},async()=>rows);
 const names=()=>root.walk().filter(node=>node.tagName==='H3').map(node=>node.textContent);
 await catalog.load();
 const city=input(root,'site-filter-city'),state=input(root,'site-filter-state');
 const zip=input(root,'site-filter-zip'),street=input(root,'site-filter-street');
 city.value='Atlanta';state.value='ga';city.oninput();
 assert.deepEqual(names(),['Alpha','Beta']);
 zip.value='005';zip.oninput();
 assert.deepEqual(names(),['Alpha']);
 zip.value='';city.value='';state.value='';street.value='main';street.oninput();
 assert.deepEqual(names(),['Alpha','Legacy']);
 catalog.clear();
 assert.equal(city.value,'');
});

test('catalog saves, preserves failed input, refreshes selectors, and retains blocked rows',async()=>{
 document.body.replaceChildren();
 let rows=[],failSave=true,blocked=true,refreshes=0,confirmText='';
 globalThis.confirm=text=>{confirmText=text;return true;};
 const send=async(url,method='GET',data)=>{
  if(method==='GET')return rows.map(row=>({...row}));
  if(method==='POST'){
   if(failSave)throw new Error('Site already exists');
   rows.push({...data,version:'v1'});return;
  }
  if(method==='PUT'){rows[0]={...rows[0],...data,version:'v2'};return;}
  if(blocked)throw new Error('Site is in use');
  rows=[];return;
 };
 const root=new Node('div'),catalog=createCatalogManagement('site',root,async()=>{refreshes++;},send);
 catalog.setCanWrite(true);await catalog.load();
 button(root,'Add site').onclick();
 let editor=form();input(editor,'name').value='Central';input(editor,'phone').value='555';
 input(editor,'street').value='123 Main St, Suite 2';input(editor,'city').value='Atlanta';
 input(editor,'state').value='GA';input(editor,'zip').value='00501';
 await submit(editor);
 assert.equal(input(editor,'name').value,'Central');
 assert.equal(editor.walk().find(node=>node.className==='catalog-error').textContent,'Site already exists');
 failSave=false;await submit(editor);
 assert.equal(rows[0].street,'123 Main St, Suite 2');
 assert.equal(rows[0].city,'Atlanta');assert.equal(rows[0].state,'GA');assert.equal(rows[0].zip,'00501');
 assert.equal(refreshes,1);
 assert.ok(root.walk().some(node=>node.tagName==='H3'&&node.textContent==='Central'));
 button(root,'Edit').onclick();editor=form();input(editor,'phone').value='123';await submit(editor);
 assert.equal(rows[0].phone,'123');assert.equal(refreshes,2);
 button(root,'Edit').onclick();editor=form();input(editor,'phone').value='discard';button(editor,'Cancel').onclick();
 assert.equal(rows[0].phone,'123');
 await button(root,'Delete').onclick();
 assert.equal(confirmText,'Delete Central?');
 assert.ok(root.walk().some(node=>node.tagName==='H3'&&node.textContent==='Central'));
 assert.ok(root.walk().some(node=>node.textContent==='Site is in use'));
 blocked=false;await button(root,'Delete').onclick();
 assert.equal(rows.length,0);assert.equal(refreshes,3);
 catalog.setCanWrite(false);
 assert.equal(button(root,'Add site').hidden,true);
});

test('catalog load errors remain retryable',async()=>{
 let attempts=0;
 const root=new Node('div'),catalog=createCatalogManagement('association',root,async()=>{},async()=>{if(!attempts++)throw new Error('Offline');return [];});
 await catalog.load();
 assert.ok(root.walk().some(node=>node.textContent==='Offline'));
 await button(root,'Retry').onclick();
 assert.ok(root.walk().some(node=>node.textContent==='No associations found.'));
});

test('read-only catalogs hide write actions and in-flight saves cannot repeat',async()=>{
 document.body.replaceChildren();
 let resolveSave,writes=0;
 const root=new Node('div'),catalog=createCatalogManagement('official',root,async()=>{},async(url,method='GET')=>{
  if(method==='GET')return [{id:1,firstName:'Ann',lastName:'Smith',version:'v1'}];
  writes++;return new Promise(resolve=>{resolveSave=resolve;});
 });
 catalog.setCanWrite(false);await catalog.load();
 assert.ok(root.walk().some(node=>node.textContent==='Ann Smith'));
 assert.equal(button(root,'Add official').hidden,true);
 assert.equal(button(root,'Edit'),undefined);assert.equal(button(root,'Delete'),undefined);
 catalog.setCanWrite(true);button(root,'Add official').onclick();
 const editor=form();input(editor,'firstName').value='Bob';input(editor,'lastName').value='Smith';
 const pending=submit(editor);await submit(editor);
 assert.equal(writes,1);
 resolveSave();await pending;
});

test('association assignor table stages edits, additions and removals until association save',async()=>{
 document.body.replaceChildren();
 const record={id:'GOLLC',name:'Georgia Officials LLC',version:'v1',assignorContacts:[
  {name:'Alex',phone:'555-0100',email:'alex@example.com'},
  {name:'Jamie',phone:'',email:''}
 ]};
 let saved;
 globalThis.confirm=()=>true;
 const root=new Node('div');
 const catalog=createCatalogManagement('association',root,async()=>{},async(_url,method='GET',data)=>{
  if(method==='GET')return [record];
  saved=data;
 });
 catalog.setCanWrite(true);await catalog.load();
 button(root,'Edit').onclick();
 const editor=form();
 const editors=()=>editor.walk().filter(node=>node.className==='association-assignor-fields');
 const action=(name,index=0)=>editor.walk().filter(node=>node.tagName==='BUTTON'&&node.title===name)[index];
 action('Edit').onclick();
 const fields=()=>editors()[0].walk().filter(node=>node.tagName==='INPUT');
 assert.equal(editors()[0].tagName,'DIALOG');
 assert.equal(editors()[0].open,true);
 fields()[1].value='discard';
 button(editor,'Cancel assignor').onclick();
 assert.equal(editors()[0].open,false);
 action('Edit').onclick();
 assert.equal(fields()[1].value,'555-0100');
 fields()[1].value='555-0101';
 button(editor,'Save assignor').onclick();
 button(editor,'Add assignor').onclick();
 fields()[0].value='Morgan';
 button(editor,'Save assignor').onclick();
 action('Delete',1).onclick();
 assert.equal(saved,undefined);
 assert.equal(record.assignorContacts[0].phone,'555-0100');
 await submit(editor);
 assert.deepEqual(saved.assignorContacts,[
  {name:'Alex',phone:'555-0101',email:'alex@example.com'},
  {name:'Morgan',phone:'',email:''}
 ]);
 assert.equal(saved.version,'v1');
});
