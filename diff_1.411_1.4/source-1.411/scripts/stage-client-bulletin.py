"""Stage the reviewed UTF-8 bulletin source as the retail client's GBK INI."""
import argparse
import configparser
from pathlib import Path

SOURCE = Path(__file__).resolve().parents[1] / 'assets/client-config/bulletin.ini'
FLAGS = (1, 1, 3, 2, 3, 3, 1, 1, 1, 1, 3) + (6,) * 11

def bulletin_bytes():
    text = SOURCE.read_text(encoding='utf-8').replace('\r\n', '\n')
    config = configparser.ConfigParser(interpolation=None)
    config.read_string(text)
    if config.sections() != ['bulletin']:
        raise ValueError('Unexpected bulletin sections')
    section = config['bulletin']
    expected = {'vs', 'count'} | {'bulletin%d' % n for n in range(1, 23)} | {'flag%d' % n for n in range(1, 23)}
    if set(section) != expected or section.getint('count') != 22 or section.getint('vs') != 1:
        raise ValueError('Expected exactly 22 numbered bulletins')
    for index, flag in enumerate(FLAGS, 1):
        if not section['bulletin%d' % index] or section.getint('flag%d' % index) != flag:
            raise ValueError('Unexpected bulletin/flag %d' % index)
    return (text.rstrip('\n') + '\n').replace('\n', '\r\n').encode('gbk')

if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    target = args.client_root / 'bulletin.ini'
    data = bulletin_bytes()
    if args.check:
        if target.read_bytes() != data:
            raise ValueError('Client bulletin differs from the reviewed source')
    else:
        target.write_bytes(data)
    print('PASS: 22 reviewed bulletins, original flags, GBK/CRLF; ' + str(target))
