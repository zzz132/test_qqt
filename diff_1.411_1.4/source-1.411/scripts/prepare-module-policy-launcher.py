"""Prepare the local launch-flow overlay without activating deferred global scans.

This only creates reviewable source/overlay files. It does not build, install,
start the game, or read other processes. The selected flow must remain the
installed 2e346533 flow plus the ordinary game-directory module check.
"""
import argparse
import hashlib
import json
import pathlib
import subprocess

ROOT = pathlib.Path(__file__).resolve().parents[1]
BASE = '2e3465334c8290c8421ae5fc69d6ab0d7199c635'
RELATIVE = 'internal/launcherapp/client_windows.go'
ADDITION = b'\tmodules, err := manager.checkClientModules()\n\tif err != nil {\n\t\treturn Status{}, err\n\t}\n\tdefer modules.Close()\n'
ADMISSION = b'\tif err := manager.checkClientAdmission(); err != nil {\n\t\treturn Status{}, err\n\t}\n'
WATCH = b'\tguard, err := manager.startAdmissionGuard(clientEntry, instance)\n\tif err != nil {\n\t\tcleanup()\n\t\treturn Status{}, fmt.Errorf("\xe5\xae\xa2\xe6\x88\xb7\xe7\xab\xaf\xe8\xbf\x90\xe8\xa1\x8c\xe7\x8e\xaf\xe5\xa2\x83\xe6\xa3\x80\xe6\x9f\xa5\xe6\x9c\xaa\xe5\xb0\xb1\xe7\xbb\xaa\xef\xbc\x9a%w", err)\n\t}\n\tstarted = append(started, guard)\n'

def prepare(output):
    original = subprocess.check_output(['git','show',BASE+':'+RELATIVE],cwd=ROOT)
    current = (ROOT/RELATIVE).read_bytes().replace(b'\r\n',b'\n')
    assert current.count(ADMISSION)==1 and current.count(WATCH)==1 and current.count(ADDITION)==1
    assert current.replace(ADMISSION,b'',1).replace(WATCH,b'',1).replace(ADDITION,b'',1)==original, 'unreviewed parallel startup changes'
    function = original.index(b'func (manager *Manager) startClient(')
    anchor=b'\tpaths := manager.paths()\n'
    position=original.index(anchor,function)+len(anchor)
    candidate=original[:position]+ADDITION+original[position:]
    assert candidate.replace(ADDITION,b'',1)==original
    output.mkdir(parents=True,exist_ok=True)
    source=output/'client-local-selected.go'
    source.write_bytes(candidate)
    overlay=output/'local-selected-overlay.json'
    overlay.write_text(json.dumps({'Replace':{str(ROOT/RELATIVE):str(source)}},indent=2),encoding='utf-8')
    result={'startup_base':BASE,'original_sha256':hashlib.sha256(original).hexdigest(),'candidate_sha256':hashlib.sha256(candidate).hexdigest(),'only_added_game_directory_check':True,'global_runtime_admission_stays_deferred':True,'overlay':str(overlay)}
    (output/'local-selected-source.json').write_text(json.dumps(result,indent=2),encoding='utf-8')
    return result

if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('--output',type=pathlib.Path,required=True)
    args=parser.parse_args()
    print(json.dumps(prepare(args.output)))
