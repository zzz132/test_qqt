#!/usr/bin/env python3
"""Install fixed activity material scene aliases used by Client.exe category 4."""
import argparse
from pathlib import Path

def sync(root, check=False):
    for ident in (32005, 32006, 32738):
        source=root/('object/platform/platform%d_stand.img' % ident)
        destination=root/('object/item/item%d_stand.img' % ident)
        data=source.read_bytes()
        if not data.startswith(b'QQF\x1aDIMG'):raise ValueError('invalid authored activity image')
        if destination.exists() and destination.read_bytes()==data:continue
        if check:raise ValueError('missing activity scene alias: %s' % destination)
        destination.parent.mkdir(parents=True,exist_ok=True)
        destination.write_bytes(data)
    print('verified activity scene aliases 32005, 32006, 32738')

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args();sync(args.client_root,args.check)

if __name__=='__main__':main()
