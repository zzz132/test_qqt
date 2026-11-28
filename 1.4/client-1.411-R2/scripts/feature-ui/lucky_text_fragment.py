# coding: utf-8
# Fixed native cells backed by the bundled Pudding font's 2x HD planes.
qqtLuckyLabels={}
qqtLuckyTextValues={}

def qqtLuckyLabel(rect,palette='dark',center=False):
    class Label(TLabel):
        text='';textsize=12
        class children:pass
    Label.rect=rect
    cols,rows=rect[2]//7,rect[3]//18
    Label.qqtLayout=(cols,rows,palette,center)
    for i in range(cols*rows):
        class Glyph(TStatic):visible=0
        Glyph.rect=((i%cols)*7,(i//cols)*18,14,18)
        setattr(Label.children,'g%d'%i,Glyph)
    return Label

def qqtLuckyRegisterLabels(widget,path):
    layout=getattr(widget,'qqtLayout',None)
    if layout:qqtLuckyLabels[path]=layout
    children=getattr(widget,'children',None)
    if children:
        for name in dir(children):
            if not name.startswith('_'):qqtLuckyRegisterLabels(getattr(children,name),path+'.'+name)

def qqtLuckyText(path,text):
    if qqtLuckyTextValues.get(path)==text:return
    qqtLuckyTextValues[path]=text
    layout=qqtLuckyLabels.get(path)
    if not layout:
        Win_SetText(path,text)
        return
    cols,rows,palette,center=layout
    for i in range(cols*rows):Win_ShowWidget(path+'.g%d'%i,0)
    # The embedded retail Python has no codecs package: split its GBK bytes.
    value=[];offset=0
    while offset<len(text):
        size=1
        if ord(text[offset])>=128:size=2
        value.append(text[offset:offset+size]);offset+=size
    # Future GM names outside the shipped character set retain readable text.
    if [c for c in value if c not in qqtLuckyCharset and c not in '\n\r\t']:
        Win_SetText(path,text)
        return
    Win_SetText(path,'')
    lines=[[]];width=0
    for c in value:
        if c=='\r':continue
        if c=='\t':c=' '
        size=1
        if len(c)>1:size=2
        if c=='\n' or width+size>cols:
            lines.append([]);width=0
        if c=='\n':continue
        lines[-1].append((c,size));width+=size
    # Oversized server text retains the legacy label rendering.
    if len(lines)>rows:
        Win_SetText(path,text)
        return
    for y,line in enumerate(lines):
        x=0
        if center:x=(cols-sum([size for c,size in line]))//2
        for c,size in line:
            if c!=' ':
                key=''.join(['%02x'%ord(b) for b in c])
                child=path+'.g%d'%(y*cols+x)
                Win_SetImg(child,'object/ui/lucky/font/'+palette+'_'+key+'.img')
                Win_ShowWidget(child,1)
            x+=size
