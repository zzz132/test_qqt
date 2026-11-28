"""Pinned original sprite cells used by the native shop number label."""
import hashlib
from pathlib import Path

MONEY_ATLAS = 'object/ui/common/numberMoney.img'
MONEY_ORIGINAL_SHA256 = '3e05965c5c83fc8b2bf46c3acd7782f8399de2d74e6d2b17f80f70c0b2a995c7'
MONEY_HD_SHA256 = 'd59a1d01c2717102b421dcc8a4ba91128336634d4b2941198a744c90d9375fc7'
GAMEUI_SHA256 = '7c18158c32f2cd9f6af02586493b7ae1ce157ebf9fd54f3bd7b6a55bbf0f592d'


def original_money_atlas(path: Path) -> bytes:
    data = path.read_bytes()
    if hashlib.sha256(data).hexdigest() != MONEY_ORIGINAL_SHA256:
        raise ValueError('Original currency atlas differs from the verified 9x13-cell baseline')
    return data
