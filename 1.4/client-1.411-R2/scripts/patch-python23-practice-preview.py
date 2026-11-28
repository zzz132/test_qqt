#!/usr/bin/env python3
"""Append only the pending-bubble preview widgets to an installed uiGame.pyc.

Mirrors patch-python23-practice-journal.py: the existing payload is preserved
byte for byte, one marker-delimited block is replaced, and the module is
rewritten through the reviewed Python 2.3 writer. No existing uiGame feature is
regenerated or dropped.
"""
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
        raise ValueError('expected one existing uiGame feature payload')
    previous = payloads[0]
    boundary = b'\n# QQT_PREVIEW_APPEND_BEGIN\n'
    previous = previous.split(boundary)[0]
    module_path = Path(__file__).with_name('patch-python23-feature-ui.py')
    spec = importlib.util.spec_from_file_location('feature_ui', module_path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    fragment = Path(__file__).with_name('feature-ui') / 'practice_preview_game_fragment.py'
    escaped = module.ascii_gbk_source(fragment.read_text(encoding='utf-8'))
    # A preview failure must never keep the game screen from opening; it is
    # logged locally like the journal fragment does.
    addition = ("\nqqtPracticePreviewReady=0\ntry:\n exec(" + repr(escaped) + ")\n"
                " qqtPracticePreviewReady=1\nexcept:\n import sys\n"
                " qqtPreviewError=open('practice-preview-error.log','a')\n"
                " qqtPreviewError.write(str(sys.exc_info()[1])+'\\n')\n qqtPreviewError.close()\n")
    combined = previous + boundary + addition.encode('ascii')
    module.payload_for = lambda unused: combined
    destination.parent.mkdir(parents=True, exist_ok=True)
    if source.resolve() != destination.resolve():
        shutil.copy2(source, destination)
    module.patch(destination, Path(__file__).with_name('feature-ui') / 'uiGame.py')
    module.verify(destination, Path(__file__).with_name('feature-ui') / 'uiGame.py')
    return len(combined)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    arguments = parser.parse_args()
    print('preview UI payload bytes:', patch(arguments.source, arguments.destination))
