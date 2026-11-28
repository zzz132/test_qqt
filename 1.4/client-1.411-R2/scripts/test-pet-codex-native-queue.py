"""Go wire fixtures -> compiled production receiver -> retail Python23 UI.

TDR layout expansion and UI widgets are fixture boundaries; no game/network runs.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import sys


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--fixtures', type=Path, required=True)
    p.add_argument('--compiler', type=Path, required=True)
    p.add_argument('--python-dll', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    args = p.parse_args()
    root = Path(__file__).resolve().parents[1]
    out = args.output.resolve()
    out.mkdir(parents=True, exist_ok=True)
    fixtures = json.loads(args.fixtures.read_text(encoding='utf-8'))
    assert [f['page'] for f in fixtures] == list(range(6))
    decoded = bytearray()
    for fixture in fixtures:
        wire = bytes.fromhex(fixture['raw_payload_hex'])
        size = struct.unpack('>H', wire[4:6])[0]
        assert len(wire) == 6+size+24 and size <= 500
        assert wire[6:6+size] == ('QQT_PET_CODEX|%d|' % fixture['uin']+fixture['message']).encode('gbk')
        source, identity = struct.unpack('>II', wire[6+size:14+size])
        assert (source, identity) == (0, 0x4000)
        native = bytearray(0x800)
        struct.pack_into('<H', native, 4, size)
        native[6:6+size] = wire[6:6+size]
        struct.pack_into('<II', native, 0x406, source, identity)
        decoded.extend(native)
    (out/'records.bin').write_bytes(decoded)
    cpp = r'''
#include "adventure_notices.h"
#include <cassert>
#include <fstream>
int main() {
    std::ifstream input("records.bin",std::ios::binary);
    std::ofstream output("replies.bin",std::ios::binary);
    assert(input && output);
    unsigned char data[0x800]{};
    for(int page=0;page<6;++page) {
        assert(input.read(reinterpret_cast<char*>(data),sizeof(data)));
        assert(QqtAdventureNotices::Capture(data));
        std::string reply=QqtAdventureNotices::Pop();
        uint32_t size=static_cast<uint32_t>(reply.size());
        output.write(reinterpret_cast<char*>(&size),4);
        output.write(reply.data(),size);
        assert(QqtAdventureNotices::Pop().empty());
        uint32_t forged=1000001;
        std::memcpy(data+0x406,&forged,4);
        assert(!QqtAdventureNotices::Capture(data));
        forged=0;std::memcpy(data+0x406,&forged,4);
        std::memcpy(data+0x40a,&forged,4);
        assert(!QqtAdventureNotices::Capture(data));
    }
    assert(output.good());
}
'''
    (out/'receiver.cpp').write_text(cpp, encoding='ascii')
    subprocess.run([str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                    '-I', str(root/'native/qqt-features'), str(out/'receiver.cpp'), '-o', str(out/'receiver.exe'),
                    '-lbcrypt', '-luser32'], check=True)
    subprocess.run([str(out/'receiver.exe')], cwd=out, check=True)
    subprocess.run([sys.executable, str(root/'scripts/test-pet-codex-python23.py'),
                    '--python-dll', str(args.python_dll.resolve()), '--output', str(out/'verify-python23.py'),
                    '--native-replies', str(out/'replies.bin')], check=True)
    (out/'receipt.json').write_text(json.dumps({
        'status': 'pass', 'pages': 6,
        'fixtures_sha256': hashlib.sha256(args.fixtures.read_bytes()).hexdigest(),
        'replies_sha256': hashlib.sha256((out/'replies.bin').read_bytes()).hexdigest(),
        'scope': __doc__,
    }, indent=2), encoding='utf-8')


if __name__ == '__main__':
    main()
