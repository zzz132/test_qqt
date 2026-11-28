'use strict';
// Plain-text document editor; preview receives the same resolved lines as the game.
window.GMActivityNotice=(()=>{
 const clone=x=>JSON.parse(JSON.stringify(x));
 const labels={time:'活动时间',daily:'每日领取与购买',drops:'竞技与 BOSS 掉落',adventure:'探险掉落',pickup:'拾取规则',offers:'兑换奖励',convert:'材料换糖币',cleanup:'材料清理',lottery:'抽取与奖励',pity:'首次保底',prizes:'奖池概率'};
 const tokens=['活动名称','开始时间','获取截止','兑换截止','每日领取数量','材料名称','购买单价','每日限购','单抽价格','十连价格','保底次数','保底奖励'];
 const node=(tag,text,cls)=>{const e=document.createElement(tag);if(text!==undefined)e.textContent=text;if(cls)e.className=cls;return e;};
 let active=null,artPromise=null;
 const loadImage=src=>new Promise((resolve,reject)=>{const image=new Image();image.onload=()=>resolve(image);image.onerror=()=>reject(Error('预览字库或控件加载失败，请刷新页面'));image.src=src;});
 function art(){return artPromise||(artPromise=Promise.all([loadImage('/gm/notice-preview.png'),loadImage('/gm/notice-font.png'),fetch('/gm/notice-glyphs.json').then(r=>{if(!r.ok)throw Error('预览字库索引读取失败');return r.json();})]));}
 async function api(path,data){const r=await fetch('/gm/api/activities/'+path,{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});const value=await r.json();if(!r.ok)throw Error(value.error||value.message||'请求失败');return value;}
 function mount(root,config,{readOnly=false,onSaved=()=>{},onDirty=()=>{}}={}){
  if(active){active.alive=false;if(active.cleanup)active.cleanup();}
  const state={alive:true,serial:0,busy:false,previewKey:null,configDirty:false};active=state;
  const fields=document.getElementById('configFields'),changed=()=>{state.configDirty=true;};
  if(fields){fields.addEventListener('input',changed);fields.addEventListener('change',changed);state.cleanup=()=>{fields.removeEventListener('input',changed);fields.removeEventListener('change',changed);};}
  let dirty=false;
  const requireSaved=()=>{if(state.configDirty)throw Error('玩法配置有未保存的修改，请先点击页面底部的“保存新版本”，再预览或发布公告。');};
  const base=clone(config),defaults=base.kind==='lottery'?['time','lottery','pity','prizes']:['time','daily','drops','adventure','pickup','offers','convert','cleanup'];
  let doc=clone(base.notice_draft||base.notice||{title:'',blocks:defaults.map(module=>({kind:'rules',module}))});
  root.replaceChildren();root.append(node('h3','公告与规则'),node('p','保存草稿不会改变玩家看到的公告。预览与发布使用已保存的玩法配置；修改价格、奖励或时间后，请先保存玩法配置。','help'));
  const meta=node('p',base.notice?'当前已有已发布公告；编辑区显示最新草稿。':'当前沿用自动规则；以下编辑内容发布后才会显示。','help');root.append(meta);
  const titleLabel=node('label','弹窗标题（留空沿用活动名称）'),title=node('input');title.value=doc.title;title.maxLength=160;title.disabled=readOnly;title.id='noticeTitle';titleLabel.append(title);root.append(titleLabel);
  const rows=node('div',undefined,'notice-blocks'),toolbar=node('div',undefined,'notice-toolbar'),message=node('p','','help');message.setAttribute('role','status');root.append(rows,toolbar,message);
  const canvas=node('canvas');canvas.width=368;canvas.height=326;canvas.className='notice-preview';canvas.setAttribute('aria-label','游戏公告预览');
  const scroll=node('input');scroll.type='range';scroll.min='0';scroll.value='0';scroll.max='0';scroll.setAttribute('aria-label','滚动预览正文');
  const position=node('span','尚未预览'),previewArea=node('div',undefined,'notice-preview-area');previewArea.append(canvas,scroll,position);root.append(previewArea);
  let rendered=null,assets=null;
  function invalidate(){dirty=true;state.previewKey=null;rendered=null;message.textContent='草稿有修改，请重新预览。';onDirty();}
  title.oninput=()=>{doc.title=title.value;invalidate();};
  function button(text,fn,edit=false){const b=node('button',text);b.type='button';b.disabled=edit&&readOnly;b.onclick=async()=>{if(state.busy||!state.alive)return;state.busy=true;b.disabled=true;try{await fn();}catch(e){if(state.alive)message.textContent=e.message;}finally{state.busy=false;if(state.alive)b.disabled=edit&&readOnly;}};return b;}
  function select(options,value){const e=node('select');for(const [v,t]of options){const o=node('option',t);o.value=v;e.append(o);}e.value=value;e.disabled=readOnly;return e;}
  function editRows(){
   rows.replaceChildren();doc.blocks.forEach((block,i)=>{
    const row=node('section',undefined,'notice-block'),head=node('div',undefined,'notice-block-heading');head.append(node('strong','第 '+(i+1)+' 段'));
    const kind=select([['heading','小标题'],['body','正文'],['emphasis','重点提示'],['rules','自动规则模块']],block.kind);
    kind.onchange=()=>{doc.blocks[i]=kind.value==='rules'?{kind:'rules',module:'time'}:{kind:kind.value,text:block.text||'请填写内容'};invalidate();editRows();};head.append(kind);
    for(const [text,delta]of [['上移',-1],['下移',1]]){const b=button(text,()=>{const j=i+delta;if(j<0||j>=doc.blocks.length)return;[doc.blocks[i],doc.blocks[j]]=[doc.blocks[j],doc.blocks[i]];invalidate();editRows();},true);b.disabled=readOnly||i+delta<0||i+delta>=doc.blocks.length;head.append(b);}
    head.append(button('删除',()=>{doc.blocks.splice(i,1);invalidate();editRows();},true));row.append(head);
    if(block.kind==='rules'){const module=select(Object.entries(labels),block.module);module.onchange=()=>{block.module=module.value;invalidate();};row.append(module,node('p','内容按实际配置生成；移除这一段仅隐藏规则说明，不会关闭对应玩法。','help'));}
    else {const text=node('textarea');text.value=block.text;text.rows=block.kind==='heading'?2:4;text.maxLength=4000;text.disabled=readOnly;text.setAttribute('aria-label','第 '+(i+1)+' 段内容');text.oninput=()=>{block.text=text.value;invalidate();};row.append(text);
     const vars=select([['','插入配置变量'],...tokens.map(t=>[t,t])],'');vars.onchange=()=>{if(!vars.value)return;const token='【'+vars.value+'】';text.setRangeText(token,text.selectionStart,text.selectionEnd,'end');block.text=text.value;vars.value='';invalidate();text.focus();};row.append(vars);
    }rows.append(row);
   });
  }
  function ink(ctx,text,x,y,color){
   const [,atlas,glyphs]=assets;let px=x;
   for(const c of text){const g=glyphs[c];if(!g)throw Error('预览字库缺少字符：'+c);const [gx,gy,width]=g;const tile=document.createElement('canvas');tile.width=width;tile.height=12;const tc=tile.getContext('2d');tc.drawImage(atlas,gx,gy,width,12,0,0,width,12);tc.globalCompositeOperation='source-in';tc.fillStyle=color;tc.fillRect(0,0,width,12);ctx.drawImage(tile,px,y);px+=width;}
  }
  function draw(){if(!rendered||!assets)return;const ctx=canvas.getContext('2d');ctx.imageSmoothingEnabled=false;ctx.clearRect(0,0,368,326);ctx.drawImage(assets[0],0,0);ink(ctx,rendered.title,38,37,'#fff');const start=Number(scroll.value);for(const [i,line]of rendered.lines.slice(start,start+9).entries())ink(ctx,line.text,38,75+17*i,['#5a6871','#162c3e','#993a24'][line.style]||'#5a6871');ink(ctx,'以本期服务器配置为准。',38,284,'#5a6871');if(rendered.lines.length>9)ink(ctx,'滚动查看完整规则',38,237,'#fff');position.textContent=`第 ${Math.min(start+1,rendered.lines.length)}～${Math.min(start+9,rendered.lines.length)} 行 / 共 ${rendered.lines.length} 行（游戏每屏 9 行）`;}
  scroll.oninput=()=>{try{draw();}catch(e){message.textContent=e.message;}};
  async function preview(published=false){requireSaved();const serial=++state.serial;const document=published?(base.notice||null):clone(doc);const [value,artwork]=await Promise.all([api('notice-preview',{config:base,document}),art()]);if(!state.alive||serial!==state.serial)return;rendered=value;assets=artwork;scroll.max=String(Math.max(0,value.lines.length-9));scroll.value='0';draw();state.previewKey=published?null:JSON.stringify(doc);message.textContent=published?'正在查看已发布内容。':'预览成功；可保存草稿或发布。';}
  async function save(action){if(readOnly)return;requireSaved();if(action==='publish'&&state.previewKey!==JSON.stringify(doc)){message.textContent='请先预览当前草稿，确认标题和换行后再发布。';return;}const value=await api('notice',{id:base.id,revision:base.revision,action,document:action==='default'?null:doc});if(!state.alive)return;await onSaved(value);}
  toolbar.append(button('添加正文',()=>{if(doc.blocks.length>=48)throw Error('最多 48 段');doc.blocks.push({kind:'body',text:'请填写活动介绍'});invalidate();editRows();},true),button('添加规则模块',()=>{const module=Object.keys(labels).find(m=>!doc.blocks.some(b=>b.module===m));if(!module)throw Error('所有模块均已添加');doc.blocks.push({kind:'rules',module});invalidate();editRows();},true),button('预览草稿',()=>preview()),button('查看已发布',()=>preview(true)),button('保存公告草稿',()=>save('draft'),true),button('发布公告',()=>save('publish'),true),button('恢复默认自动规则',async()=>{if(window.confirm('将发布默认自动规则，现有公告仍保留在历史版本中。是否继续？'))await save('default');},true));
  editRows();if(readOnly)preview().catch(e=>{if(state.alive)message.textContent=e.message;});
  return {value:()=>clone(doc),apply(c){if(dirty)c.notice_draft=clone(doc);return c;}};
 }
 return {mount};
})();
