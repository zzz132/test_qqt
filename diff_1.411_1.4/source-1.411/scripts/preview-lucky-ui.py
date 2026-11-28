"""Render the native Lucky Star declarations and shipped art, without a game.

The page is first executed in the original Python 2.3 interpreter. Geometry,
label glyph placements, prize image paths and visibility come from its output.
"""
import argparse,ast,hashlib,importlib.util,json,os,struct,subprocess,zipfile
from pathlib import Path
from PIL import Image,ImageDraw,ImageFont
ROOT=Path(__file__).resolve().parents[1]

def load(name):
    spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name)
    m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m);return m

def decode(data,frame=0):
    assert data[:8]==b'QQF\x1aDIMG'
    count=struct.unpack_from('<I',data,16)[0];cw,ch=struct.unpack_from('<2I',data,32);offset=40
    for n in range(count):
        _,x,y,mode=struct.unpack_from('<IiiI',data,offset);offset+=16
        if mode==0:continue
        w,h,stride=struct.unpack_from('<3I',data,offset);offset+=12
        size=w*h*(4 if mode==8 else 3 if mode in (3,16) else 2 if mode==1 else 1)
        raw=data[offset:offset+size];offset+=size
        if n!=frame:continue
        key=hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',mode,w,h)+raw).digest()
        if mode==8:im=Image.frombytes('RGBA',(w,h),raw,'raw','BGRA')
        elif mode in (1,3):
            px=[]
            for i in range(w*h):
                v=struct.unpack_from('<H',raw,i*2)[0];r,g,b=v>>11,(v>>5)&63,v&31
                a=255 if mode==1 else min(255,raw[w*h*2+i]*255//32)
                px.append(((r<<3)|(r>>2),(g<<2)|(g>>4),(b<<3)|(b>>2),a))
            im=Image.new('RGBA',(w,h));im.putdata(px)
        else:raise ValueError(('unsupported preview frame mode',mode))
        return im,(cw,ch),(x,y),key
    raise ValueError('Missing frame')

def main():
    p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True);p.add_argument('--output',type=Path,required=True);p.add_argument('--rules-json',type=Path);p.add_argument('--ten',action='store_true');a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
    assets=load('install-lucky-ui-assets.py');stage=a.output/'staged';assets.stage(stage);assets.stage(stage,check=True);load('install-task-ui-assets.py').stage(stage)
    fixture=load('test-lucky-star-python23.py');patch=load('patch-python23-feature-ui.py')
    charset=json.loads((ROOT/'assets/lucky-ui/charset.json').read_text('utf-8'))
    script=fixture.SETUP+'\nqqtLuckyCharset={'+','.join(repr(c.encode('gbk'))[1:]+':1' for c in charset)+'}\n'
    script+='\nimport marshal\nf=open('+repr(str(a.client_root.resolve()/'res/uiRes/uiShop.pyc').encode('gbk'))[1:]+',"rb");f.read(8);shop_code=marshal.load(f);f.close()\n'
    script+=r"""
class TTip: pass
def code_path(code,path):
 for name in path.split('/'):
  code=[v for v in code.co_consts if type(v)==type(code) and v.co_name==name][0]
 return code
body=code_path(shop_code,'UI_children_shop/children/fruitMachine')
UI_children_shop.children.fruitMachine=type(TStatic)('fruitMachine',(TStatic,),type(lambda:None)(body,globals())())
"""
    for name in ('special_activities_fragment.py','lucky_text_fragment.py','lucky_star_fragment.py'):
        script+='\nexec %r\n'%patch.ascii_gbk_source((ROOT/'scripts/feature-ui'/name).read_text('utf-8'))
    view='state\tlucky-star-2026\t1\t1792886400\t欢乐星\t10月24日 00:00 至 11月24日 00:00\t规则\nwallet\t993000\t0\t0\nlottery\t5000\t50\t200\t20\t0\t1\n'
    for grade,key,name,item,qty,weight in [('S','frost-moon-cat','霜月猫爵×1',28083,1,50),('A','purple-crystal','紫水晶×5',20057,5,1950),('B','blue-crystal','蓝水晶×5',20056,5,3500),('C','cyan-crystal','青水晶×5',20055,5,4000),('D','money','糖币×5000',0,5000,500)]:
        view+='prize\t%s\t%s\t%d\t%d\t%d\t%s\n'%(key,name,item,qty,weight,grade)
    script+='\nview='+repr(view.encode('gbk'))[1:]+'\n'
    script+='import nt\nnt.chdir('+repr(str(a.client_root.resolve()).encode('gbk'))[1:]+')\n'
    script+='rewardName='+repr('霜月猫爵卡'.encode('gbk'))[1:]+'\nrewardMessage='+repr('获得奖励'.encode('gbk'))[1:]+'\n'
    script+='previewItemNames='+repr({20055:'青水晶'.encode('gbk'),20056:'蓝水晶'.encode('gbk'),20057:'紫水晶'.encode('gbk')}).replace("b'","'")+'\n'
    rules=json.loads(a.rules_json.read_text('utf-8')) if a.rules_json else {}
    rule_pages=rules.get('pages') or ([rules['rules']] if rules.get('rules') else [])
    script+='rulePackets=['+','.join(repr(page.encode('gbk'))[1:] for page in rule_pages)+']\n'
    script+='previewCount=%d\n'%(10 if a.ten else 1)
    script+=r"""
clockValue=[100.0]
qqtActivityTime.clock=lambda:clockValue[0]
itemList=itemCFG.itemList
itemList[28083]=('petcard',28083,rewardName)
for item,name in previewItemNames.items():
 old=itemList[item];itemList[item]=(old[0],old[1],name)
state=qqtActivityAccountState();state['views']['lucky-star-2026']=qqtActivityParse(view)
qqtActivitySelected='lucky-star-2026';qqtActivityChannel='lottery';qqtActivityOpenFlag=1
qqtLuckyEntryAccount=account;qqtLuckyEntryUntil=200.0
state['list']=[['lucky-star-2026',1,'Lucky','Draw']];state['message']='';state['readRequest']=None
Win_ShowWidget(qqtLuckyRoot,1);Win_ShowWidget('UI.shop.fruitMachine',1)
snapshots=[];previewSpecial=False
def snapshot():
 widgets=[]
 def dump(widget,path,ox=0,oy=0):
  rect=getattr(widget,'rect',(0,0,0,0));x,y=ox+rect[0],oy+rect[1]
  if not visible.get(path,getattr(widget,'visible',1)):return
  img=images.get(path,getattr(widget,'bkimage',''));txt=texts.get(path,getattr(widget,'caption',''))
  frame=0
  if path.endswith('.light'):frame=int((clockValue[0]-qqtLuckyAnimation['started'])/0.15)%7
  if not enabled.get(path,1) and getattr(widget,'framescheme',None):frame=1
  if img or txt:
   pos=getattr(widget,'bkimagepos',(0,0))
   widgets.append((path,(x,y,rect[2],rect[3]),img,txt,getattr(widget,'bkImgFlag',0),drawColors.get(path,getattr(widget,'drawcolor',(20,70,105,255))),getattr(widget,'textstyle',0),frame,pos,sourceRects.get(path),drawRects.get(path)))
  children=getattr(widget,'children',None)
  if children:
   entries=[]
   for name in dir(children):
    if not name.startswith('_'):
     child=getattr(children,name);entries.append((getattr(child,'initlayer',0),name,child))
   entries.sort()
   for layer,name,child in entries:dump(child,path+'.'+name,x,y)
 if previewSpecial:dump(UI_children_shop.children.taskDlg,'UI.shop.taskDlg',-401,-12)
 else:
  dump(UI_children_shop.children.fruitMachine,'UI.shop.fruitMachine')
  dump(QQTLuckyPanel,qqtLuckyRoot)
 phase='idle'
 if qqtLuckyAnimation:phase=qqtLuckyAnimation['phase']
 snapshots.append((clockValue[0]-100,phase,len([command for command in sent if ' draw ' in command]),widgets))
qqtLuckyMode(previewCount);qqtLuckyRender();snapshot()
popupSnapshot=None
if rulePackets:
 QQTLuckyPanel.children.activityRules.__dict__['OnClick'](None)
 def previewRuleReply(request,body):
  for i in range(0,len(body),100):
   encoded=''.join(['%02x'%ord(c) for c in body[i:i+100]])
   qqtReceiveActivities('QQTACT1|%d|%s|%d|%d|%s'%(account,request['token'],i//100+1,(len(body)+99)//100,encoded))
 previewRuleReply(qqtLuckyRules.request,view)
 rulePages={}
 for body in rulePackets:rulePages[qqtActivityParse(body)['rule-page'][2]]=body
 while qqtLuckyRules.request:
  request=qqtLuckyRules.request
  assert request['offset'] in rulePages,'Preview fixture must contain every rules page'
  previewRuleReply(request,rulePages[request['offset']])
 assert qqtLuckyRules.data,'Preview requires a complete local rules snapshot'
 snapshot();popupSnapshot=snapshots.pop()
 QQTLuckyRulesDialog.children.confirm.__dict__['OnClick'](None)
qqtLuckyDraw();pending=state['pending']
# A recorded synthetic server receipt exercises a fast response, not RNG.
won=view.replace('993000','988000').replace('200\t20\t0','200\t21\t1')+'result\t1\t'+rewardMessage+'\t28083\t1\ndraw-result\tfrost-moon-cat\t0\n'
if previewCount==10:
 won=won.replace('988000','948000').replace('200\t21\t1','200\t30\t1')
 won+='draw-batch\t10\t50000\n'
 samples=['cyan-crystal','blue-crystal','cyan-crystal','purple-crystal','money','blue-crystal','cyan-crystal','purple-crystal','blue-crystal','frost-moon-cat']
 for i,key in enumerate(samples):
  prize=[p for p in state['views'][qqtActivitySelected]['prizes'] if p[0]==key][0]
  won+='draw-item\t%d\t%s\t%s\t%d\t%d\t0\n'%(i,prize[0],prize[1],prize[2],prize[3])
for i in range(0,len(won),100):
 chunk=won[i:i+100];encoded=''.join(['%02x'%ord(c) for c in chunk])
 qqtReceiveActivities('QQTACT1|%d|%s|%d|%d|%s'%(account,pending['token'],i//100+1,(len(won)+99)//100,encoded))
for i in range(75):
 clockValue[0]=100.05+i*0.1
 qqtLuckyTick(qqtLuckyRoot+'.timer');snapshot()
 if not qqtLuckyBusy():break
assert snapshots[-1][1]=='done'
assert len([command for command in sent if ' draw ' in command])==1 and images['UI.shop.fruitMachine.item2'].endswith('petcard28083.img')
"""
    special='state\thalloween\t1\t1792886400\t万圣节活动\t2026年万圣节活动\t规则\nwallet\t100000\t0\t0\ndates\t1792771200\t1794585600\t1794844800\nbalance\t32005\t0\nbalance\t32006\t0\nquota\tnormal\t普通竞技\t0\t8\nquota\tboss5\tBOSS糖果\t0\t6\nquota\tboss10\tBOSS礼盒\t0\t8\n'
    for key,name,cost,item,qty,limit in [('signin','每日糖果',0,32005,1,1),('buy-candy','购买糖果',5000,32005,1,2),('bg','万圣场景背景',20,32001,1,1),('bubble1','幻月幽灵',50,32003,1,1),('bubble2','水晶南瓜',60,32004,1,1),('pet1','幽糖巫喵',15,28081,1,1),('pet2','绯月魅喵',25,28082,1,1),('pet3','夜幕猫爵',35,28084,1,1),('crystal','炫水晶',55,20065,1,1)]:
        currency=0 if key in ('signin','buy-candy') else 32006 if key.startswith('pet') or key=='crystal' else 32005
        special+='action\t%s\t%s\t%d\t%d\t%d\t%d\t0\t%d\t1\t活动奖励\n'%(key,name,currency,cost,item,qty,limit)
    script+='specialView='+repr(special.encode('gbk'))[1:]+'\n'
    script+=r"""
qqtLuckyBatchClose()
extra=[]
oldSnapshots=snapshots;snapshots=[]
state['views'][qqtActivitySelected]['prizes'].append(['sixth','Extra reward',20055,5,100,'D'])
qqtLuckyRender();snapshot()
QQTLuckyPanel.children.next.__dict__['OnClick'](None);snapshot()
extra=snapshots;snapshots=[]
previewSpecial=True
qqtActivityChannel='special';qqtActivitySelected='halloween';qqtActivityScroll=0;qqtActivitySelection=0
qqtActivityOpenFlag=1;state['pending']=None;state['readRequest']=None;state['message']=''
state['views']['halloween']=qqtActivityParse(specialView)
state['list']=[['halloween',1,'Halloween','Exchange']]
for item,kind,index in [(32001,'bg',1001),(32003,'bomb',1002),(32004,'bomb',1003),(32005,'platform',32005),(32006,'platform',32006)]:
 itemList[item]=(kind,index,'')
Win_ShowWidget('UI.shop.taskDlg',1);Win_ShowWidget(qqtActivityRoot,1);qqtActivityTaskVisibility(1);qqtActivityRender();snapshot()
extra+=snapshots;snapshots=oldSnapshots
"""
    script+='\nf=open('+repr(str(a.output.resolve()/'extra-states.txt'))+",'w');f.write(repr(extra));f.close()\n"
    script+='\nf=open('+repr(str(a.output.resolve()/'popup-state.txt'))+",'w');f.write(repr(popupSnapshot));f.close()\n"
    script+='\nf=open('+repr(str(a.output.resolve()/'render-states.txt'))+",'w');f.write(repr(snapshots));f.close()\n"
    script+='\nqqtActivityChannel=\"lottery\";qqtActivitySelected=\"lucky-star-2026\";previewSpecial=False\nqqtLuckyBatchClose();qqtLuckyRender();snapshot()\nf=open('+repr(str(a.output.resolve()/'restored-state.txt'))+",'w');f.write(repr(snapshots[-1]));f.close()\n"
    source=a.output/'render-input.py';source.write_bytes(script.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client_root.resolve()/'python23.dll'),'-ScriptFile',str(source.resolve())],check=True)
    states=ast.literal_eval((a.output/'render-states.txt').read_text('ascii'))
    original=load('stage-hd-ui.py').archive_reader(a.client_root);pets=load('original_pet_archives.py')
    idx=(stage/'res/qqt-hd/index.bin').read_bytes();hd={idx[o:o+32]:idx[o+32:o+80] for o in range(12,len(idx),80)}
    from functools import lru_cache
    @lru_cache(maxsize=4096)
    def sprite(path,frame=0):
        if (stage/path).is_file():data=(stage/path).read_bytes()
        elif '/icon/forge/' in path:
            n=int(Path(path).stem[5:])
            with zipfile.ZipFile(ROOT/('build-assets/resource-cache/item-zips/forge/forge%d.zip'%n)) as z:data=z.read('forge%d/forge%d.img'%(n,n))
        elif '/petcard/' in path:data=pets.read_resource('felines',path)
        else:data=original(path)
        im,size,origin,key=decode(data,frame);row=hd.get(key)
        if row:
            blob=(stage/'res/qqt-hd/pixels'/(row[16:].hex()+'.bin')).read_bytes();w,h=struct.unpack_from('<2I',blob,8)
            im=Image.frombytes('RGBA',(w,h),blob[16:],'raw','BGRA')
        else:im=im.resize((im.width*2,im.height*2),Image.Resampling.NEAREST)
        canvas=Image.new('RGBA',(size[0]*2,size[1]*2));canvas.alpha_composite(im,(origin[0]*2,origin[1]*2));return canvas
    background=sprite('object/ui/bg/bg_shop.img').copy()
    for x,name in [(16,'func'),(83,'adorn'),(150,'equip'),(217,'pet')]:background.alpha_composite(sprite('object/ui/shop/tab_'+name+'.img'),(x*2,7*2))
    background.alpha_composite(sprite('object/ui/lucky/tab.img',1),(568,14))
    atlas=Image.open(a.client_root/'res/GBK12.bmp').convert('L')
    @lru_cache(maxsize=256)
    def retail_text(text,color):
        text=text.encode('latin1').decode('gbk');width=sum(6 if len(c.encode('gbk'))==1 else 12 for c in text)
        result=Image.new('RGBA',(width,12));x=0
        for c in text:
            code=c.encode('gbk');advance=6
            if len(code)==1:gx,gy=code[0]*12,0
            else:gx,gy=(code[1]-64)*12,(code[0]-129+3)*12;advance=12
            result.paste(tuple(color),(x,0,x+advance,12),atlas.crop((gx,gy,gx+advance,gy+12)));x+=advance
        return result.resize((width*2,24),Image.Resampling.NEAREST)
    def render(widgets,special=False):
        bg=background.copy()
        if special:
            bg=Image.new('RGBA',(800,1080),(20,45,60,255))
        for path,(x,y,w,h),img,txt,flags,color,style,frame,pos,sourceRect,drawRect in widgets:
            if img:
                art=sprite(img,frame);ox,oy=(x+pos[0])*2,(y+pos[1])*2
                if sourceRect and drawRect:
                    sx,sy,sw,sh=sourceRect;dx,dy,dw,dh=drawRect
                    art=art.crop((sx*2,sy*2,(sx+sw)*2,(sy+sh)*2)).resize((dw*2,dh*2),Image.Resampling.LANCZOS)
                    ox+=dx*2;oy+=dy*2
                if flags&1:ox+=(w*2-art.width)//2
                if flags&2:oy+=(h*2-art.height)//2
                bg.alpha_composite(art,(ox,oy))
            if txt:
                art=retail_text(txt,tuple(color));ox,oy=x*2,y*2
                if style&1:ox+=(w*2-art.width)//2
                if style&2:oy+=(h*2-art.height)//2
                bg.alpha_composite(art,(ox,oy))
        return bg.convert('RGB')
    extra=ast.literal_eval((a.output/'extra-states.txt').read_text('ascii'))
    render(extra[0][3]).crop((0,0,860,700)).save(a.output/'lucky-page1.png')
    render(extra[1][3]).crop((0,0,860,700)).save(a.output/'lucky-page2.png')
    render(extra[2][3],True).save(a.output/'special-activities-preview.png')
    popup=ast.literal_eval((a.output/'popup-state.txt').read_text('ascii'))
    if popup:render(popup[3]).crop((0,0,860,1200)).save(a.output/'lucky-rules-dialog.png')
    idle=render(states[0][3]);done=render(states[-1][3])
    # Keep the full shop as evidence; a separate close-up exposes the layer edges.
    idle.save(a.output/'lucky-star-full-preview.png')
    idle.crop((0,0,930,1200)).save(a.output/'lucky-star-preview.png')
    done.crop((0,0,930,1200)).save(a.output/'lucky-star-result.png')
    # Crop the actual shared modal at its original shop coordinates.
    done.crop((436,182,1162,858)).save(a.output/'lucky-congratulations.png')
    restored=ast.literal_eval((a.output/'restored-state.txt').read_text('ascii'))
    render(restored[3]).save(a.output/'lucky-after-close.png')
    stages=[states[0],next(v for v in states if v[1]=='spin'),next(v for v in states if v[1]=='brake'),states[-1],restored]
    strip=Image.new('RGB',(860*5,500))
    for i,v in enumerate(stages):strip.paste(render(v[3]).crop((0,700,860,1200)),(860*i,0))
    strip.save(a.output/'machine-states.png')
    animation=[render(v[3]).resize((800,600),Image.Resampling.LANCZOS) for v in states]
    animation=[animation[0]]*6+animation[1:]+[animation[-1]]*20+[render(restored[3]).resize((800,600),Image.Resampling.LANCZOS)]*15
    animation[0].save(a.output/'lucky-star-animation.gif',save_all=True,append_images=animation[1:],duration=100,loop=0,optimize=False)
    phases=[v[1] for v in states]
    assert all(p in phases for p in ('idle','spin','brake','done'))
    centres={next(w[2] for w in v[3] if w[0]=='UI.shop.fruitMachine.item2') for v in states}
    assert len(centres)==5 and all(v[2]==1 for v in states[1:])
    report={'source':'real retail fruitMachine PYC declarations + reviewed feature suffix, original assets, synthetic server receipt',
            'game_launched':False,'draw_commands':states[-1][2],'duration_seconds':states[-1][0],
            'phases':list(dict.fromkeys(phases)),'server_result':'frost-moon-cat','mascot_source':'original tip.img',
            'price':5000,'draw_quantity':10 if a.ten else 1,'first_rare_pity':200,'frame_count':len(states),'distinct_centre_icons':len(centres)}
    (a.output/'preview-verification.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),'utf-8')
    print('PASS: original PYC geometry/layers, native assets and one-request spin/brake/reveal sequence; offline previews saved')

if __name__=='__main__':main()
