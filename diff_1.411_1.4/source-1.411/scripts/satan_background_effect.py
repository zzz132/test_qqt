"""Approved Satan effect: original fixed geometry, star pulses and broad sweep.

Adapted from the supplied build_set.py visual formulas. Never executes source
archive scripts. Smoke displacement and moving mist are intentionally omitted.
"""
import math
import numpy as np
from PIL import Image

def background_frames(master):
    base=np.asarray(master);rgb=base[:,:,:3].astype(np.float32)/255
    h,w=rgb.shape[:2];yy,xx=np.mgrid[:h,:w].astype(np.float32);x=xx/(w-1);y=yy/(h-1)
    def smooth(z):z=np.clip(z,0,1);return z*z*(3-2*z)
    def spot(cx,cy,rx,ry):return np.exp(-2*(((x-cx)/rx)**2+((y-cy)/ry)**2))
    def periodic(z):return (z+.7)%1.4-.7
    hard=(x>=.39)&(x<=.61)&(y<=.20)
    dx=np.maximum(np.maximum(.39-x,x-.61),0);dy=np.maximum(y-.20,0)
    feather=np.clip(np.sqrt(dx*dx+dy*dy)/.018,0,1)
    smoke=smooth((x-.14)/.09)*smooth((.86-x)/.09)*smooth((y-.43)/.12)*smooth((.82-y)/.07)
    lum=rgb@np.array([.2126,.7152,.0722],dtype=np.float32);silver=np.clip((lum-.16)/.60,0,1)
    edge=np.clip((abs(x-.5)*2)**5+(abs(y-.5)*2)**5,0,1)
    cool=np.array([.82,.90,1.0],dtype=np.float32)
    high=[];native=[]
    fixed_high=master.resize((208,208),Image.Resampling.LANCZOS)
    fixed_native=fixed_high.resize((104,104),Image.Resampling.LANCZOS)
    def protect_skull(frame,base):
        n=frame.width
        box=(round(n*.41),0,round(n*.59),round(n*.18))
        frame.paste(base.crop(box),box)
        return frame
    for i in range(6):
        theta=2*math.pi*i/6
        angle=np.arctan2(y-.5,x-.5)/(2*math.pi)
        rim=(.5+.5*np.cos(2*math.pi*angle-theta))**8
        pearls=smooth((x-.13)/.035)*smooth((.87-x)/.035)*smooth((y-.12)/.03)*smooth((.285-y)/.03)
        travel=np.exp(-2*(periodic(x-(-.2+1.4*i/6))/.26)**2)
        floor=spot(.5+.28*math.sin(theta),.84,.22,.028)
        light=np.clip((.50*rim*edge*(.20+.80*silver)+.75*travel*pearls*silver+.24*floor)*feather*(1-smoke),0,.85)
        result=rgb+(1-rgb)*light[:,:,None]*cool
        for j,(cx,cy) in enumerate([(.303,.058),(.697,.058),(.151,.425),(.846,.355),(.50,.86)]):
            pulse=(.5+.5*math.cos(theta-j*1.15))**3
            cross=spot(cx,cy,.055,.006)+spot(cx,cy,.006,.055)+.35*spot(cx,cy,.023,.023)
            result+=(1-result)*np.clip(.90*pulse*cross*feather*(1-smoke),0,1)[:,:,None]*cool
        a=base.copy();a[:,:,:3]=np.clip(np.rint(result*255),0,255).astype('uint8');a[hard]=base[hard]
        frame=protect_skull(Image.fromarray(a).resize((208,208),Image.Resampling.LANCZOS),fixed_high)
        high.append(frame);native.append(protect_skull(frame.resize((104,104),Image.Resampling.LANCZOS),fixed_native))
    return native,high
