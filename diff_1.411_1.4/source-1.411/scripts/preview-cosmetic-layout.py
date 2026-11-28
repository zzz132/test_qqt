"""Render packed cosmetic resources against original UI assets, without game."""
import argparse,hashlib,io,json,struct,subprocess,zipfile
from pathlib import Path
from PIL import Image,ImageDraw,ImageFont
ROOT=Path(__file__).resolve().parents[1]
FONT='C:/Windows/Fonts/msyh.ttc'
BOLD='C:/Windows/Fonts/msyhbd.ttc'

def unpack(d):
    count=struct.unpack_from('<I',d,16)[0];offset=40;out=[]
    for _ in range(count):
        _,x,y,m,w,h,stride=struct.unpack_from('<Iii4I',d,offset);assert m==8
        b=d[offset+28:offset+28+w*h*4];out.append((Image.frombytes('RGBA',(w,h),b,'raw','BGRA'),hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',m,w,h)+b).digest()));offset+=28+w*h*4
    return out

def pack(category,id,before=None):
    relative=f'build-assets/resource-cache/item-zips/{category}/{category}{id}.zip'
    if before:
        data=subprocess.check_output(['C:/Program Files/Git/cmd/git.exe','-c','safe.directory='+ROOT.as_posix(),'show',before+':'+relative],cwd=ROOT)
    else:data=(ROOT/relative).read_bytes()
    return zipfile.ZipFile(io.BytesIO(data))

def sprite(category,id,action='stand',index=0,before=None,icon=False):
    with pack(category,id,before) as z:
        path=f'payload/res/uiRes/icon/{category}/{category}{id}.img' if icon else f'payload/object/{category}/{category}{id}_{action}.img'
        frames=unpack(z.read(path));native,key=frames[index%len(frames)]
        idx=z.read('payload/HDIndex.bin')
        for o in range(12,len(idx),80):
            if idx[o:o+32]==key:
                blob=z.read('payload/res/qqt-hd/pixels/'+idx[o+48:o+80].hex()+'.bin');w,h=struct.unpack_from('<2I',blob,8)
                return Image.frombytes('RGBA',(w,h),blob[16:],'raw','BGRA')
    raise ValueError(path)

def text(im,xy,s,size=24,color='white',edge=False,bold=False):
    ImageDraw.Draw(im).text(xy,s,font=ImageFont.truetype(BOLD if bold else FONT,size),fill=color,stroke_width=1 if edge else 0,stroke_fill='#184569' if edge else None)

def native(art,path):return Image.open(art/(path.replace('/','__')+'.000.png')).convert('RGBA')

def main():
    p=argparse.ArgumentParser();p.add_argument('--art',type=Path,required=True);p.add_argument('--output',type=Path,required=True);p.add_argument('--before',default='abaa5c21');a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
    role=native(a.art,'object/ui/room/char/boy.img');role.thumbnail((72,112),Image.Resampling.LANCZOS)
    avatar=native(a.art,'object/ui/room/char/icon_boy.img');avatar.thumbnail((82,82),Image.Resampling.LANCZOS)
    def paste(im,asset,x,y):im.alpha_composite(asset,(round(x),round(y)))
    # Original shop panel, rendered at 2x. Coordinates follow retail declarations.
    shop=native(a.art,'object/ui/bg/bg_shop.img').resize((1600,1200),Image.Resampling.NEAREST)
    paste(shop,sprite('bg',1002),441*2,99*2)
    paste(shop,role,474*2,139*2)
    paste(shop,sprite('namecard',1001),475*2,218*2)
    text(shop,(884,508),'装饰',24,'#eefeff',True)
    icons=[('bomb',1001),('bomb',1002),('bomb',1003),('bg',1002),('bomb',1004),('namecard',1001),('platform',32005),('platform',32006)]
    for i,(category,number) in enumerate(icons):
        x=442+(i%5)*69;y=285+(i//5)*69
        paste(shop,sprite(category,number,icon=True),2*(x+7),2*(y+7))
        if category=='platform':text(shop,(2*(x+29),2*y),'0017' if number==32005 else '0002',22,'#a9ffff',True)
    shop=shop.crop((430*2,84*2,796*2,493*2))
    board=Image.new('RGBA',(1500,1200),'#10273b')
    text(board,(30,18),'外观修复 · 实际资源排版预览',30,bold=True)
    text(board,(30,62),'恢复内测先行者与装饰 001 / 昵称分区 / 装备数量 0001 继续隐藏',19,'#afd0e7')
    text(board,(30,104),'商城与装备栏',23,bold=True);paste(board,shop,30,145)
    text(board,(800,104),'房间：上排昵称，下排纪念文字',23,bold=True)
    room=Image.new('RGBA',(264,274),'#32454c')
    frame=native(a.art,'object/ui/room/btn_playerup.img');paste(room,frame.resize((frame.width*2,frame.height*2),Image.Resampling.NEAREST),14,16)
    paste(room,sprite('bg',1002),18*2,24*2)
    paste(room,role,52*2,64*2)
    paste(room,sprite('namecard',1001,'walk'),9*2,6*2)
    text(room,(50*2,7*2),'花粥',22,'#fff2fc',True,bold=True)
    paste(board,room,800,150)
    text(board,(1100,173),'“内测”从素材小字',19,'#afd0e7')
    text(board,(1100,205),'变为清晰的独立标识',19,'#afd0e7')
    text(board,(1100,270),'纪念字与昵称分行',19,'#afd0e7')
    text(board,(800,450),'大厅 / 好友列表：奖励名片可显示',23,bold=True)
    lobby=Image.new('RGBA',(650,52),'#303740');paste(lobby,sprite('namecard',1001),14,2)
    # Same name area as retail playerInfo1: (168,6,120,12), above background.
    text(lobby,(336,6),'花粥',22,'#ffc8ed',True,bold=True);text(lobby,(588,2),'♂',30,'#5bf2f0')
    paste(board,lobby,800,492)
    text(board,(800,585),'对局：昵称 / 纪念字 / 原称号分行',23,bold=True)
    hud=sprite('namecard',1001,'trigger').resize((532,172),Image.Resampling.NEAREST)
    paste(hud,avatar.resize((144,144),Image.Resampling.NEAREST),8,15)
    text(hud,(178,20),'花粥',36,'white',True,bold=True)
    text(hud,(280,116),'江湖白丁',36,'white',True)
    paste(board,hud,800,632)
    text(board,(800,835),'“内测先行者”和“001”直接来自资源图片。',18,'#afd0e7')
    text(board,(800,866),'花粥、江湖白丁为昵称与原称号的排版示例。',18,'#afd0e7')
    text(board,(30,991),'泡泡：调整后（极光保持原样）',23,bold=True)
    labels=['剑魄鎏睿','幻月幽灵','水晶南瓜','极光漫舞']
    for j,name in enumerate(labels):
        x=440+j*240
        paste(board,sprite('bomb',1001+j),x,989)
        text(board,(x-7,1110),name,21,'#d4e9f8')
    text(board,(30,1165),'未启动游戏。使用打包资源与原版控件坐标合成；人物立绘为原版占位，昵称/称号为示例。',18,'#92b6cd')
    board.convert('RGB').save(a.output/'cosmetics-layout-preview.png')
    # Stress preview uses longer example names; memorial text remains in packed pixels.
    stress=Image.new('RGBA',(1500,520),'#10273b')
    text(stress,(25,20),'较长昵称排版核对 · 原资源合成',28,bold=True)
    roomlong=room.copy()
    paste(roomlong,sprite('namecard',1001,'walk'),18,12)
    text(roomlong,(100,14),'极光漫舞测试',20,'#fff2fc',True,bold=True)
    paste(stress,roomlong,25,90)
    lobbylong=Image.new('RGBA',(650,52),'#303740')
    paste(lobbylong,sprite('namecard',1001),14,2)
    text(lobbylong,(336,6),'极光漫舞昵称测试',22,'#ffc8ed',True,bold=True)
    text(lobbylong,(588,2),'♂',30,'#5bf2f0')
    paste(stress,lobbylong,350,100)
    hudlong=sprite('namecard',1001,'trigger').resize((532,172),Image.Resampling.NEAREST)
    paste(hudlong,avatar.resize((144,144),Image.Resampling.NEAREST),8,15)
    text(hudlong,(178,20),'极光漫舞昵称测试',36,'white',True,bold=True)
    text(hudlong,(280,116),'江湖白丁',36,'white',True)
    paste(stress,hudlong,350,230)
    text(stress,(25,465),'昵称、称号为示例；纪念字与编号来自实际名片资源。未运行游戏。',20,'#afd0e7')
    stress.convert('RGB').save(a.output/'memorial-long-nickname-preview.png')
    # Compare every bubble at identical scale, then animate all actual frames.
    compare=Image.new('RGBA',(1320,700),'#10273b')
    text(compare,(28,20),'同倍率资源对比：上排修改前，下排修改后',28,bold=True)
    text(compare,(28,70),'按主体放大，整段动画统一缩放；极光资源包保持不变',19,'#afd0e7')
    animations=[]
    for phase in range(12):
        c=compare.copy()
        for j,label in enumerate(labels):
            x=125+j*300
            for row,before in enumerate([a.before,None]):
                im=sprite('bomb',1001+j,index=phase%4,before=before)
                paste(c,im,x+(128-im.width)//2,135+row*190)
            text(c,(x-10,470),label,23,'#e1f0fa')
        text(c,(28,160),'前',26);text(c,(28,350),'后',26)
        bg=sprite('bg',1002,index=phase%6)
        paste(c,bg.resize((156,156),Image.Resampling.LANCZOS),100,520)
        card=sprite('namecard',1001,'trigger',index=phase%6)
        paste(c,card,335,550)
        text(c,(650,560),'下方同步展示六帧背景与对局名片。',22,'#afd0e7')
        animations.append(c.convert('RGB'))
    animations[0].save(a.output/'cosmetics-before-after.png')
    animations[0].save(a.output/'cosmetics-animation.gif',save_all=True,append_images=animations[1:],duration=220,loop=0)
    print(a.output/'cosmetics-layout-preview.png')
if __name__=='__main__':main()
