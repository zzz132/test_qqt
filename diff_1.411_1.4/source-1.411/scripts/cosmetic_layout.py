"""Game-size cosmetics derived only from supplied original frame pixels.

Crop, resize, relocate and extend existing artwork. No generated beta artwork,
replacement font or regenerated animation is used.
"""
from PIL import Image, ImageChops, ImageFilter

RESAMPLE = Image.Resampling.LANCZOS


def source_patch(frame, target, feather=8):
    """Clear an old label by interpolating its existing border pixels.

    A deterministic Coons patch interpolates the four surrounding edges;
    it avoids stretching a donor rectangle with visible seams. No generated art.
    """
    import numpy as np
    x0,y0,x1,y1=target
    pixels=np.asarray(frame,dtype=np.float32)
    w,h=x1-x0,y1-y0
    top=pixels[y0,x0:x1];bottom=pixels[y1-1,x0:x1]
    left=pixels[y0:y1,x0];right=pixels[y0:y1,x1-1]
    u=np.linspace(0,1,w,dtype=np.float32)[None,:,None]
    v=np.linspace(0,1,h,dtype=np.float32)[:,None,None]
    corner=(1-v)*((1-u)*top[0]+u*top[-1])+v*((1-u)*bottom[0]+u*bottom[-1])
    patch=(1-v)*top[None,:,:]+v*bottom[None,:,:]+(1-u)*left[:,None,:]+u*right[:,None,:]-corner
    patch=Image.fromarray(np.clip(patch,0,255).astype('uint8'),'RGBA').filter(ImageFilter.GaussianBlur(14))
    # A short edge blend retains surrounding ornament boundaries.
    from PIL import ImageDraw
    mask=Image.new('L',(w,h),0)
    ImageDraw.Draw(mask).rectangle((feather,feather,w-feather-1,h-feather-1),fill=255)
    mask=mask.filter(ImageFilter.GaussianBlur(max(1,feather/3)))
    frame.paste(patch,(x0,y0),mask)


def source_capsule(frame, box):
    """Cut the supplied capsule pixels; no replacement digits or glyphs."""
    from PIL import ImageDraw
    part=frame.crop(box).convert('RGBA')
    mask=Image.new('L',part.size,0)
    ImageDraw.Draw(mask).rounded_rectangle((1,1,part.width-2,part.height-2),radius=(part.height-2)//2,fill=255)
    part.putalpha(ImageChops.multiply(part.getchannel('A'),mask))
    return part


def original_letters(frame):
    # Expanded source coordinates. Dilate white glyph cores to retain the
    # original blue outline/shadow; never draw text with a replacement font.
    part=frame.crop((302,102,806,214)).convert('RGBA')
    mask=Image.new('L',part.size)
    mask.putdata([255 if r>205 and g>205 and b>220 else 0 for r,g,b,a in part.getdata()])
    mask=mask.filter(ImageFilter.MaxFilter(17)).filter(ImageFilter.GaussianBlur(0.6))
    part.putalpha(ImageChops.multiply(part.getchannel('A'),mask))
    return part


def square_source(frame, size, donor):
    """Fill transparent corners using the supplied blue interior texture."""
    from PIL import ImageDraw
    base=frame.crop(donor).resize(size,RESAMPLE).convert('RGBA')
    base.putalpha(255)
    base.alpha_composite(frame.resize(size,RESAMPLE))
    # Thin straight outline completes the requested rectangular geometry.
    ImageDraw.Draw(base).rectangle((0,0,size[0]-1,size[1]-1),outline=(175,230,255,255),width=2)
    return base


def beta_background(frames):
    high=[]
    for original in frames:
        edited=original.copy()
        plaque=source_capsule(original,(521,173,733,239))
        source_patch(edited,(513,165,741,246))
        # Enlarge the ORIGINAL 内测 plaque; all stars and digits remain source pixels.
        plaque=plaque.resize((482,150),RESAMPLE)
        edited.alpha_composite(plaque,((edited.width-plaque.width)//2,150))
        high.append(square_source(edited,(208,208),(410,400,850,850)))
    return [v.resize((104,104),RESAMPLE) for v in high],high


# Rectangles are native pixels; these leave the existing nickname/rank rows free.
MEMORIAL_LAYOUT = {
    'stand': ((106,1,50,10),(122,12,19,8)),
    'walk': ((4,19,50,10),(91,20,19,8)),
    'trigger': ((70,18,40,8),(112,18,19,8)),
}


def beta_namecard(frames, size, action, expanded):
    from PIL import ImageOps
    high=[]
    for index,original in enumerate(frames):
        edited=original.copy()
        if action=='stand':
            source_patch(edited,(525,24,991,115))
            source_patch(edited,(1301,78,1416,111),feather=2)
            donor=(405,35,510,105)
        elif action=='walk':
            source_patch(edited,(305,27,640,109))
            donor=(350,40,600,100)
        else:
            source_patch(edited,(296,96,812,218))
            source_patch(edited,(767,214,950,298))
            donor=(380,210,600,235)
        physical=(size[0]*2,size[1]*2)
        if action=='walk':
            panel=edited.crop(donor).resize(physical,RESAMPLE).convert('RGBA');panel.putalpha(255)
            panel.alpha_composite(square_source(edited,(physical[0],36),donor))
            from PIL import ImageDraw
            ImageDraw.Draw(panel).rectangle((0,0,physical[0]-1,physical[1]-1),outline=(175,230,255,255),width=2)
        else:
            panel=square_source(edited,physical,donor)
        parts=(original_letters(expanded[index]),source_capsule(expanded[index],(773,219,944,290)))
        for part,(x,y,w,h) in zip(parts,MEMORIAL_LAYOUT[action]):
            part=ImageOps.contain(part,(w*2,h*2),RESAMPLE)
            panel.alpha_composite(part,(x*2+(w*2-part.width)//2,y*2+(h*2-part.height)//2))
        high.append(panel)
    return [v.resize(size,RESAMPLE) for v in high],high


# Enlarging the canvas from 46 to 64 moves its center by 9 logical pixels.
# Apply this to scene DIMG placement only; never crop artwork or shift icons.
BUBBLE_SCENE_OFFSET = (-9, 0)


def expanded_bubble_frames(frames, number):
    # Use one union box for the entire sequence; fitting each frame separately
    # would make the bubble breathe or jump as ghost ornaments move.
    boxes=[v.getchannel('A').point(lambda a:255 if a>=8 else 0).getbbox() for v in frames]
    box=(min(b[0] for b in boxes),min(b[1] for b in boxes),max(b[2] for b in boxes),max(b[3] for b in boxes))
    targets={1001:(52,54),1002:(62,55),1003:(54,54)}
    limit=targets[number]
    factor=min(limit[0]*2/(box[2]-box[0]),limit[1]*2/(box[3]-box[1]))
    fitted=(round((box[2]-box[0])*factor),round((box[3]-box[1])*factor))
    high=[]
    for frame in frames:
        canvas=Image.new('RGBA',(128,114))
        part=frame.crop(box).resize(fitted,RESAMPLE)
        canvas.alpha_composite(part,((128-fitted[0])//2,112-fitted[1]))
        high.append(canvas)
    return [v.resize((64,57),RESAMPLE) for v in high],high


def retail_bubble_frames(frames):
    """Fit a whole reviewed animation to the retail 46x57 placement canvas."""
    boxes=[v.getchannel('A').point(lambda a:255 if a>=8 else 0).getbbox() for v in frames]
    box=(min(b[0] for b in boxes),min(b[1] for b in boxes),max(b[2] for b in boxes),max(b[3] for b in boxes))
    factor=min(88/(box[2]-box[0]),108/(box[3]-box[1]))
    fitted=(round((box[2]-box[0])*factor),round((box[3]-box[1])*factor))
    high=[]
    for frame in frames:
        canvas=Image.new('RGBA',(92,114))
        canvas.alpha_composite(frame.crop(box).resize(fitted,RESAMPLE),((92-fitted[0])//2,112-fitted[1]))
        high.append(canvas)
    return [v.resize((46,57),RESAMPLE) for v in high],high


def bubble_frames(frames, number):
    native,high=expanded_bubble_frames(frames,number)
    # Keep Ghost's existing 64px presentation and all icon artwork unchanged.
    return retail_bubble_frames(high) if number in (1001,1003) else (native,high)


def bubble_scene_offset(number):
    return BUBBLE_SCENE_OFFSET if number==1002 else (0,0)
