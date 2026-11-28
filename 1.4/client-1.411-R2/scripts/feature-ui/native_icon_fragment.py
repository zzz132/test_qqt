# coding: ascii
# Cache only image geometry, never account or reward state. GM resources are
# installed before startup, so each new process reads the new geometry.
qqtActivityIconRects={}
def qqtActivityIconRect(image):
    if image in qqtActivityIconRects:return qqtActivityIconRects[image]
    rect=(0,0,50,50)
    try:
        import struct
        f=open(image,'rb')
        try:header=f.read(68)
        finally:f.close()
        if len(header)==68 and header[:8]=='QQF\x1aDIMG':
            w,h=struct.unpack('<II',header[32:40])
            count=struct.unpack('<I',header[16:20])[0]
            if 0<w<=8192 and 0<h<=8192:rect=(0,0,int(w),int(h))
            # Trimmed single-frame icons carry their own origin; using their
            # entire frame avoids top-left drift (wings, coins, small cards).
            if count==1:
                x,y,mode,w,h=struct.unpack('<iiIII',header[44:64])
                if mode and 0<w<=8192 and 0<h<=8192:rect=(x,y,int(w),int(h))
    except (IOError,ValueError):pass
    qqtActivityIconRects[image]=rect
    return rect

def qqtActivityDrawIcon(path,image,width,height,padding=0):
    Win_SetImg(path,image)
    if not image:return
    x,y,w,h=qqtActivityIconRect(image)
    scale=min(float(width-2*padding)/w,float(height-2*padding)/h)
    dw,dh=max(1,int(w*scale+0.5)),max(1,int(h*scale+0.5))
    # Native gameUI needs BOTH rectangles. Destination alone crops the texture.
    Win_SetDrawTexRect(path,x,y,w,h)
    Win_SetDrawWinRect(path,(width-dw)//2,(height-dh)//2,dw,dh)
