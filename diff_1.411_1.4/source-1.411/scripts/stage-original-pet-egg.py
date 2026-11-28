"""Stage exact installed-1.31 pet ground egg bytes into an explicit candidate client."""
from pathlib import Path
import argparse,hashlib,importlib.util,json
RESOURCE='object/item/item28001_stand.img'
EXPECTED='822d86c45e42e9576c30e4a99839f49ae7888cc35129298818babef06c6627c1'
def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--client-root',type=Path,required=True);p.add_argument('--asset',type=Path,default=Path(__file__).resolve().parents[1]/'assets/client-config/original-pet-egg/item28001_stand.img');p.add_argument('--report',type=Path,required=True);a=p.parse_args()
 root=a.client_root.resolve();task=Path(__file__).resolve().parents[2]
 if not root.is_relative_to(task/'candidate'):p.error('target must be inside this task candidate directory')
 data=a.asset.read_bytes()
 if hashlib.sha256(data).hexdigest()!=EXPECTED:raise ValueError('not the audited installed 1.31 egg')
 spec=importlib.util.spec_from_file_location('balance',Path(__file__).with_name('build-client-balance-assets.py'));m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
 before=m.read_archive_resource(root,RESOURCE);m.replace_archive_resource(root,RESOURCE,data)
 loose=root/RESOURCE;loose.parent.mkdir(parents=True,exist_ok=True);m.atomic_pet_file(loose,data)
 assert m.read_archive_resource(root,RESOURCE)==data and loose.read_bytes()==data
 a.report.parent.mkdir(parents=True,exist_ok=True);a.report.write_text(json.dumps({'resource':RESOURCE,'before_sha256':hashlib.sha256(before).hexdigest(),'after_sha256':EXPECTED,'bytes':len(data),'indexed_and_loose_equal':True,'scope':'candidate resources only; native gameplay and HD recipes unchanged'},indent=2),encoding='utf8')
if __name__=='__main__':main()
