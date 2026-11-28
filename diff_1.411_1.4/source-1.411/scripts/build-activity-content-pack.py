#!/usr/bin/env python3
"""Build a data-only GM activity ZIP from a JSON descriptor and PNG sequences.

Example item descriptor (paths relative to the descriptor):
{"schema":1,"items":[{"id":33000,"category":"platform","name":"活动材料",
"description":"活动收集材料","frames":["frames/00.png","frames/01.png"],
"icon":"icon.png"}],"bundles":[]}
No source scripts or executable files are included in the package.
"""
import argparse
import json
from pathlib import Path
import struct
import zipfile
from PIL import Image, ImageOps


CATEGORIES = "platform bg bomb cap fhadorn bhadorn thadorn hair mask eye mouth ear cloth cladorn fpack npack leg foot huanying footprint frame enter namecard namecardbound petcard".split()
STILL = set("platform bg bomb namecard namecardbound frame enter petcard".split())
ACTIONS = set("stand walk slow wait cry die faint lose sit trigger win birth snow stand_m walk_m cry_m die_m faint_m lose_m trigger_m wait_m win_m slow_m sit_m birth_m snow_m".split())
def encode(frames, directions=1, logical_size=None, origin=(0,0)):
    if directions not in (1,4) or not frames or len(frames)%directions or len(frames)//directions>32:raise ValueError("each direction needs 1..32 frames")
    width,height=frames[0].size
    data=bytearray(b"QQF\x1aDIMG"+struct.pack("<8I",65537,24,len(frames),directions,0,0,*(logical_size or (width,height))))
    for image in frames:
        if image.size!=(width,height): raise ValueError("frames must use one canvas size")
        data+=struct.pack("<Iii4I",0,*origin,8,width,height,(width*4+7)&~7)
        data+=image.tobytes("raw","BGRA")
    if len(data)>8<<20: raise ValueError("one native image exceeds 8 MB")
    return bytes(data)


def image(root,name):
    path=(root/name).resolve()
    if root not in path.parents or path.suffix.lower()!=".png":raise ValueError("PNG paths must stay inside the descriptor folder")
    with Image.open(path) as src:
        if src.width<1 or src.height<1 or src.width>1024 or src.height>1024: raise ValueError("PNG dimensions must be 1..1024")
        frame=src.convert("RGBA")
        if not frame.getchannel("A").getbbox():raise ValueError("transparent empty PNG")
        return frame


def build(descriptor,output):
    config=json.loads(descriptor.read_text(encoding="utf8"));root=descriptor.resolve().parent
    if config.get("schema")!=1:raise ValueError("schema must be 1")
    files={};items=[];seen=set()
    for source in config.get("items",[]):
        item={key:source[key] for key in ("id","category","name","description")}
        ident=item["id"];category=item["category"]
        if not isinstance(ident,int) or not 33000<=ident<=33999 or ident in seen or category not in CATEGORIES:raise ValueError("invalid or duplicate activity item")
        seen.add(ident)
        for key,limit in (("name",64),("description",1024)):
            value=item[key]
            if not value or any(ch in value for ch in "\r\n\t\0") or len(value.encode("gbk"))>limit:raise ValueError("invalid native item text")
        def sequence(names,directions=1):
            return encode([image(root,name) for name in names],directions,source.get("logical_size"),source.get("origin",(0,0)))
        def icon_file(name):
            icon=image(root,name);fitted=ImageOps.contain(icon,(50,50),Image.Resampling.LANCZOS);canvas=Image.new("RGBA",(50,50));canvas.alpha_composite(fitted,((50-fitted.width)//2,(50-fitted.height)//2));return encode([canvas])
        files[f"res/uiRes/icon/{category}/{category}{ident}.img"]=icon_file(source["icon"])
        if category=="petcard":
            pet=dict(source["pet"]);stages=pet.pop("stages")
            if len(stages)!=3:raise ValueError("pet requires exactly three growth stages")
            item["pet"]=pet
            files[f"object/petcard/petcard{ident}_stand.img"]=icon_file(source["icon"])
            for stage,assets in enumerate(stages):
                model=40000+(ident-33000)*3+stage
                for action in ("stand","walk"):
                    files[f"object/pet/pet{model}_{action}.img"]=sequence(assets[action],4)
                files[f"res/uiRes/icon/pet/pet{model}.img"]=icon_file(assets.get("icon",assets["stand"][len(assets["stand"])*3//4]))
        else:
            actions=source.get("action_frames",{"stand":source.get("frames",[])})
            required={"stand"} if category in STILL else {"stand","walk"}
            if category=="cloth":required.update("slow wait cry die faint lose sit trigger win".split())
            if not required.issubset(actions) or not set(actions).issubset(ACTIONS):raise ValueError("missing or unsupported equipment action")
            item["actions"]=[a for a in actions if a!="stand"]
            directions=source.get("directions",1 if category in STILL else 4)
            for action,names in actions.items():files[f"object/{category}/{category}{ident}_{action}.img"]=sequence(names,directions)
        items.append(item)
    catalog={"schema":1,"items":items,"bundles":config.get("bundles",[])}
    files["catalog.json"]=(json.dumps(catalog,ensure_ascii=False,indent=2)+"\n").encode("utf8")
    if sum(map(len,files.values()))>128<<20:raise ValueError("expanded package exceeds 128 MB")
    output.parent.mkdir(parents=True,exist_ok=True)
    with zipfile.ZipFile(output,"w",zipfile.ZIP_DEFLATED) as archive:
        for name,data in sorted(files.items()):
            entry=zipfile.ZipInfo(name,(2026,10,21,0,0,0));entry.compress_type=zipfile.ZIP_DEFLATED;archive.writestr(entry,data)
    if output.stat().st_size>64<<20:raise ValueError("compressed package exceeds 64 MB")
    print(json.dumps({"output":str(output),"items":len(items),"bundles":len(catalog["bundles"]),"files":len(files)},ensure_ascii=False))


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--descriptor",type=Path,required=True)
    parser.add_argument("--output",type=Path,required=True)
    args=parser.parse_args();build(args.descriptor,args.output)

if __name__=="__main__":main()
