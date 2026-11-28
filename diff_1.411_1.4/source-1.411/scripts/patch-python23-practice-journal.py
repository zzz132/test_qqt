#!/usr/bin/env python3
"""Append only practice journal UI to an already working feature UI module."""
import argparse
import importlib.util
from pathlib import Path
import shutil
from xdis.load import load_module


def patch(source, destination):
    co = load_module(str(source))[3]
    payloads = []
    for value in co.co_consts:
        if isinstance(value, str):
            value = value.encode('ascii')
        if isinstance(value, bytes) and b'QQT_FEATURE_UI_V1' in value:
            payloads.append(value)
    if len(payloads) != 1:
        raise ValueError('expected one existing feature UI payload')
    previous = payloads[0]
    boundary = b'\n# QQT_JOURNAL_APPEND_BEGIN\n'
    previous = previous.split(boundary)[0]
    module_path = Path(__file__).with_name('patch-python23-feature-ui.py')
    spec = importlib.util.spec_from_file_location('feature_ui', module_path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    # This minimal backport retains the previously installed controls code.
    # Remove retired captions from that original writer as well; clearing
    # them later on the render path can expose a frame of flickering text.
    for retired in ('仅本机探险练习，不影响在线对局', '换关保留，退出后重置'):
        previous = previous.replace(module.ascii_gbk_source(retired).encode('ascii'), b'')
    fragment = Path(__file__).with_name('feature-ui') / 'practice_journal_fragment.py'
    escaped = module.ascii_gbk_source(fragment.read_text(encoding='utf-8'))
    # An optional practice panel must not prevent the original login UI from
    # opening. Log construction errors locally; successful builds never take
    # this recovery branch. Acceptance checks readiness explicitly.
    addition = ("\nqqtPracticeJournalReady=0\ntry:\n exec(" + repr(escaped) + ")\n"
                " qqtPracticeJournalReady=1\nexcept:\n import sys\n"
                " qqtJournalError=open('practice-ui-error.log','a')\n"
                " qqtJournalError.write(str(sys.exc_info()[1])+'\\n')\n qqtJournalError.close()\n")
    combined = previous + boundary + addition.encode('ascii')
    module.payload_for = lambda unused: combined
    destination.parent.mkdir(parents=True, exist_ok=True)
    if source.resolve() != destination.resolve():
        shutil.copy2(source, destination)
    module.patch(destination, Path(__file__).with_name('feature-ui') / 'uiMain.py')
    module.verify(destination, Path(__file__).with_name('feature-ui') / 'uiMain.py')
    return len(combined)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    arguments = parser.parse_args()
    print('practice UI payload bytes:', patch(arguments.source, arguments.destination))
