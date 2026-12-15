const icons={
 Edit:'M15 5l4 4M4 20l4-1 12-12a2.8 2.8 0 0 0-4-4L4 15z',
 Delete:'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 10v6m4-6v6',
 View:'M2 12s4-7 10-7 10 7 10 7-4 7-10 7-10-7-10-7z M15 12a3 3 0 1 0-6 0 3 3 0 0 0 6 0'
};

export function registryTable(label,columns){
 const table=document.createElement('table');
 table.className='registry-table';
 table.setAttribute('aria-label',label);
 const head=document.createElement('thead'), row=document.createElement('tr');
 for(const column of columns){
  const heading=document.createElement('th');
  heading.scope='col';
  heading.textContent=column;
  if(column==='Actions')heading.className='registry-action-column';
  if(column==='Amount')heading.className='registry-money';
  row.append(heading);
 }
 head.append(row);
 const body=document.createElement('tbody');
 table.append(head,body);
 return {table,body};
}

export function registryActions(){
 const cell=document.createElement('td');
 const actions=document.createElement('div');
 actions.className='registry-actions';
 cell.append(actions);
 return {cell,actions};
}

export function registryAction(action,name,onClick){
 const button=document.createElement('button');
 button.type='button';
 button.className=action==='Delete'?'registry-icon registry-delete':'registry-icon';
 button.title=action;
 button.setAttribute('aria-label',`${action} ${name}`);
 button.innerHTML=`<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${icons[action]}"/></svg>`;
 const label=document.createElement('span');
 label.className='registry-action-label';
 label.textContent=action;
 button.append(label);
 button.onclick=()=>onClick(button);
 return button;
}
