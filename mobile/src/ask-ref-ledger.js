import {apiRequest} from './auth.js';
import {config} from './config.js';
import {renderAskGameActions} from '../../internal/html/components/ask-game-actions.js';

export function bindAskRefLedger(form, result, actions){
 const submit=form.querySelector('button');
 let generation=0;
 form.onsubmit=async event=>{
  event.preventDefault();
  const question=form.elements.question.value.trim();
  if(!question||submit.disabled)return;
  const current=++generation;
  submit.disabled=true;
  result.textContent='Searching help…';
  try{
   const response=await apiRequest(new URL('/api/mobile/ask-ref-ledger',config.apiBase).href,'POST',{question});
   if(current!==generation)return;
   if(response.status===401)throw new Error('Please sign in again.');
   if(response.status!==200||!Array.isArray(response.data?.articles))throw new Error('Help is temporarily unavailable. Please try again.');
   const {answer,articles,gameFilters,canCreate}=response.data;
   result.replaceChildren();
   if(gameFilters?.length){
    renderAskGameActions(result,gameFilters,{
     ...actions,
     canCreate:canCreate&&actions.canCreate(),
     editQuestion:()=>form.elements.question.focus()
    });
    return;
   }
   if(!articles.length)result.textContent='No matching help articles. Try different keywords.';
   if(answer){
    const summary=document.createElement('p');
    summary.textContent=answer;
    result.append(summary);
   }
   for(const {question,answer} of articles){
    const article=document.createElement('article');
    article.className='game';
    const title=document.createElement('h2');
    const body=document.createElement('p');
    title.textContent=question;
    body.textContent=answer;
    article.append(title,body);
    result.append(article);
   }
  }catch(error){
   if(current===generation)result.textContent=error.message;
  }finally{
   if(current===generation)submit.disabled=false;
  }
 };
 return ()=>{
  ++generation;
  form.reset();
  result.replaceChildren();
  submit.disabled=false;
 };
}
