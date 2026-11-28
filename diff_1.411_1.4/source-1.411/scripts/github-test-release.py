"""Publish an explicitly requested test release; never print credentials."""
import json
import os
from pathlib import Path
import subprocess
import sys
import urllib.request

def token():
    credential = subprocess.run(['git','credential','fill'], input='protocol=https\nhost=github.com\n\n', text=True,capture_output=True,check=True,env={**os.environ,'GIT_TERMINAL_PROMPT':'0','GCM_INTERACTIVE':'never'})
    values=dict(line.split('=',1) for line in credential.stdout.splitlines() if '=' in line)
    secret=values.get('password')
    if not secret: raise RuntimeError('No existing GitHub credential')
    return secret

def api(path, method='GET', payload=None):
    data=json.dumps(payload).encode() if payload is not None else None
    request=urllib.request.Request('https://api.github.com/'+path,data=data,method=method,headers={'Authorization':'Bearer '+token(),'Accept':'application/vnd.github+json','User-Agent':'QQTang-release-check','Content-Type':'application/json'})
    with urllib.request.urlopen(request,timeout=60) as response: return json.load(response)

if __name__=='__main__':
    repo=api('repos/zhs924162422-crypto/qqtang-dev')
    print(json.dumps({k:repo.get(k) for k in ['full_name','html_url','private','default_branch','permissions']},ensure_ascii=False))
    releases=api('repos/'+repo['full_name']+'/releases?per_page=10')
    print(json.dumps([{'id':r['id'],'tag':r['tag_name'],'name':r['name'],'draft':r['draft']} for r in releases],ensure_ascii=False))
