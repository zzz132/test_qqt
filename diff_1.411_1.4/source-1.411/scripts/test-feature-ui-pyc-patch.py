#!/usr/bin/env python3
"""Exercise feature UI bytecode replacement on disposable client copies."""

import argparse
import hashlib
import pathlib
import shutil
import subprocess
import sys
import tempfile


MODULES = ("uiRoom", "uiMain", "uiShop", "uiGame", "uiSelRoom", "uiLogin", "uiLogo", "uiSelSect")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("ui_directory", type=pathlib.Path)
    args = parser.parse_args()
    script_dir = pathlib.Path(__file__).resolve().parent
    patcher = script_dir / "patch-python23-feature-ui.py"
    pytools = script_dir.parent / "build-assets" / "pytools"
    with tempfile.TemporaryDirectory(prefix="qqt-feature-ui-pyc-check-") as temporary:
        staging = pathlib.Path(temporary)
        for module in MODULES:
            shutil.copy2(args.ui_directory / (module + ".pyc"), staging / (module + ".pyc"))
        subprocess.run([sys.executable, str(patcher), str(staging), "--pytools", str(pytools)], check=True)
        subprocess.run([sys.executable, str(patcher), str(staging), "--pytools", str(pytools), "--check"], check=True)
        hashes = {module: hashlib.sha256((staging / (module + ".pyc")).read_bytes()).hexdigest() for module in MODULES}
        subprocess.run([sys.executable, str(patcher), str(staging), "--pytools", str(pytools)], check=True)
        for module in MODULES:
            assert hashlib.sha256((staging / (module + ".pyc")).read_bytes()).hexdigest() == hashes[module], module
        print("verified repeated patch is byte-identical")


if __name__ == "__main__":
    main()
