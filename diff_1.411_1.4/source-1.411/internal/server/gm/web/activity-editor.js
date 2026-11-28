'use strict';
// Shared by exchange and lottery editors. Uses the authenticated GM catalog.
window.GMActivityEditor=(()=>{
 const el=(tag,text,className)=>{const e=document.createElement(tag);if(text!==undefined)e.textContent=text;if(className)e.className=className;return e;};
 async function api(path){const r=await fetch('/gm/api/'+path,{credentials:'same-origin'});const data=await r.json();if(!r.ok)throw Error(data.error||data.message||'读取失败');return data;}
 const kinds={'pet-food':'宠物粮食','pet-card':'宠物卡','profile-decoration':'资料装饰','avatar-cosmetic':'角色装扮','pet-skill-book':'宠物技能书','craft-recipe':'合成书',material:'材料','forge-gem':'宝石','inventory-consumable':'消耗品','account-item':'账号物品',unknown:'未分类物品'};
 const kindName=k=>kinds[k]||k||'未分类';
 const cache=new Map(),waiting=new Map();let flushTimer;
 function remember(items){for(const item of items||[])cache.set(Number(item.id),item);}
 function lookup(id){
  id=Number(id);if(!Number.isInteger(id)||id<1)return Promise.resolve(null);
  if(cache.has(id))return Promise.resolve(cache.get(id));
  return new Promise((resolve,reject)=>{if(!waiting.has(id))waiting.set(id,[]);waiting.get(id).push({resolve,reject});if(!flushTimer)flushTimer=setTimeout(flush,0);});
 }
 async function flush(){
  flushTimer=null;const batch=new Map(waiting);waiting.clear();const ids=[...batch.keys()];
  for(let i=0;i<ids.length;i+=100){const group=ids.slice(i,i+100);try{const data=await api('items?limit=100&ids='+group.join(','));remember(data.items);for(const id of group){const item=cache.get(id)||null;for(const p of batch.get(id))p.resolve(item);}}catch(error){for(const id of group)for(const p of batch.get(id))p.reject(error);}}
 }
 function thumbnail(item){
  const box=el('span',undefined,'activity-item-image');
  if(item?.has_image){const image=el('img');image.src=item.image_url;image.alt=item.name||String(item.id);image.loading='lazy';image.decoding='async';image.onerror=()=>box.replaceChildren(el('span','图片缺失'));box.append(image);}
  else box.append(el('span','暂无图片'));
  return box;
 }
 let dialog,search,kind,onlyImages,results,notice,previous,next,pageLabel,selection,offset=0,total=0,request=0,debounce;
 const PAGE=24;
 function buildDialog(){
  dialog=el('dialog',undefined,'activity-picker activity-admin');dialog.id='activityItemPicker';dialog.setAttribute('aria-labelledby','activityPickerTitle');
  const head=el('header'),title=el('h2','看图选择物品');title.id='activityPickerTitle';const close=el('button','关闭');close.type='button';close.onclick=()=>dialog.close();head.append(title,close);
  const form=el('form',undefined,'activity-picker-search');search=el('input');search.type='search';search.placeholder='搜索名称或物品编号';search.setAttribute('aria-label','物品名称或编号');kind=el('select');kind.setAttribute('aria-label','物品分类');kind.append(new Option('全部分类',''));const submit=el('button','搜索');submit.type='submit';form.append(search,kind,submit);
  onlyImages=el('input');onlyImages.type='checkbox';const imageLabel=el('label');imageLabel.append(onlyImages,'只看有图片的物品');form.append(imageLabel);
  notice=el('p',undefined,'help');notice.setAttribute('role','status');results=el('div',undefined,'activity-picker-grid');results.id='activityPickerResults';
  const footer=el('div',undefined,'activity-picker-pages');previous=el('button','上一页');next=el('button','下一页');pageLabel=el('span');previous.type=next.type='button';footer.append(previous,pageLabel,next);
  dialog.append(head,form,notice,results,footer);document.body.append(dialog);
  form.onsubmit=e=>{e.preventDefault();clearTimeout(debounce);offset=0;load();};
  search.oninput=()=>{clearTimeout(debounce);++request;results.replaceChildren();notice.textContent='正在搜索…';previous.disabled=next.disabled=true;debounce=setTimeout(()=>{offset=0;load();},250);};
  kind.onchange=onlyImages.onchange=()=>{clearTimeout(debounce);offset=0;load();};
  previous.onclick=()=>{offset=Math.max(0,offset-PAGE);load();};next.onclick=()=>{if(offset+PAGE<total){offset+=PAGE;load();}};
  // A queued close event from the previous picker must not cancel a newly reopened selection.
  dialog.onclose=()=>{if(dialog.open)return;++request;clearTimeout(debounce);selection=null;};
 }
 async function load(){
  const serial=++request;previous.disabled=next.disabled=true;results.replaceChildren();notice.textContent='正在读取物品目录…';
  const query=new URLSearchParams({q:search.value.trim(),kind:kind.value,limit:PAGE,offset});if(onlyImages.checked)query.set('images','local');if(selection.materialOnly)query.set('activity_materials','1');
  try{
   const data=await api('items?'+query);if(serial!==request||!dialog.open)return;
   total=Number(data.total)||0;remember(data.items);const selectedKind=kind.value;kind.replaceChildren(new Option('全部分类',''));for(const k of data.kinds||[])kind.append(new Option(kindName(k),k));kind.value=selectedKind;
   notice.textContent=`共 ${total} 种物品${selection.materialOnly?' · 此处仅可选择已发布的活动材料':''}。点击图片卡片选用；缺少图片的物品会标明。`;
   for(const item of data.items||[]){const b=el('button',undefined,'activity-picker-card');b.type='button';b.dataset.chooseItem=item.id;b.setAttribute('aria-label','选择 '+item.name+'，编号 '+item.id);b.title=item.description||item.name;b.append(thumbnail(item),el('strong',item.name),el('small','ID '+item.id+' · '+kindName(item.kind)));b.disabled=item.id<1||item.id>65535||Boolean(item.reward_blocked_reason);
    if(b.disabled)b.append(el('small',item.reward_blocked_reason||'不支持作为背包奖励'));
    b.onclick=async()=>{if(!selection)return;try{await selection.onSelect(item);dialog.close();}catch(error){notice.textContent=error.message;}};results.append(b);}
   if(!data.items?.length)results.append(el('p','没有找到匹配的物品。','help'));
   pageLabel.textContent=`第 ${Math.floor(offset/PAGE)+1} / ${Math.max(1,Math.ceil(total/PAGE))} 页`;previous.disabled=offset===0;next.disabled=offset+PAGE>=total;
  }catch(error){if(serial===request&&dialog.open)notice.textContent='读取失败：'+error.message+'；可点击搜索重试。';}
 }
 function choose(options){if(!dialog)buildDialog();selection=options;offset=0;search.value='';kind.value='';onlyImages.checked=false;dialog.showModal();load();search.focus();}
 function itemField(input,{label='物品',materialOnly=false,onSelect}={}){
  const wrap=el('div',undefined,'activity-item-field'),preview=el('div',undefined,'activity-item-preview'),controls=el('div',undefined,'activity-item-controls'),pick=el('button','看图选择');pick.type='button';pick.setAttribute('aria-label','看图选择'+label);input.setAttribute('aria-label',label+'编号');
  let serial=0;async function refresh(){const current=++serial,id=Number(input.value);preview.replaceChildren(el('span',id?'读取物品…':'未选择物品','help'));if(!id)return;try{const item=await lookup(id);if(current!==serial)return;preview.replaceChildren(thumbnail(item),el('span',item?item.name:'未找到物品 '+id));}catch(error){if(current===serial)preview.textContent='物品 '+id+' · 图片读取失败';}}
  input.addEventListener('input',refresh);input.addEventListener('change',refresh);
  pick.onclick=()=>choose({materialOnly,onSelect:item=>{if(!input.isConnected||input.matches(':disabled'))return;input.value=item.id;input.dispatchEvent(new Event('input',{bubbles:true}));input.dispatchEvent(new Event('change',{bubbles:true}));if(onSelect)onSelect(item);}});
  controls.append(input,pick);wrap.append(preview,controls);refresh();return wrap;
 }
 const date=value=>value&&!value.startsWith('0001-')?new Date(value).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'未设置时间';
 return {choose,itemField,date,lookup};
})();
