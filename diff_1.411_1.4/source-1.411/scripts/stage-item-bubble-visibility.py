#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成本地 1.4 客户端，将 Scene ID 4 道具生效期间所放糖泡的不透明度调为 112/255。

该效果的绘制入口把立即数传给动画对象，GFX 按此值混合糖泡与地表。
"""

import argparse
import hashlib
import json
import os
import struct
import sys
import tempfile
from pathlib import Path

# 已审核的官方本地 1.4 客户端（runtime/client-patched/Client.exe）。
ORIGINAL_SHA256 = '99b43e54de3ec1914f782bbcb555b44f5dc20ac76369ac31ff08e23cc5152c1a'
# 本工具唯一允许生成的成品。
CANDIDATE_SHA256 = '400729e4f37fd64acd4584b9a835f148dd63fdc62f4ca3116509fcd0d4570027'
EXPECTED_SIZE = 14041088
IMAGE_BASE = 0x400000

FUNCTION_VA = 0x5DF637
CLEAR_FUNCTION_VA = 0x5DF646

# 0x5DF637 起 15 字节：正数不透明度路径（含 push 0x40 与被调用的 rel32）。
POSITIVE_SIGNATURE = bytes.fromhex('8b491485c974076a40e8a851feffc3')
# 0x5DF646 起 15 字节：显式清除/还原路径（push 0），必须保持原样。
CLEAR_SIGNATURE = bytes.fromhex('8b491485c974076a00e89951feffc3')
ALPHA_INDEX = 8            # POSITIVE_SIGNATURE 内 6A imm8 的立即数字节
ALPHA_VA = FUNCTION_VA + ALPHA_INDEX
ALPHA_OLD = 0x40
ALPHA_NEW = 0x70

PATCHED_SIGNATURE = (POSITIVE_SIGNATURE[:ALPHA_INDEX] + bytes([ALPHA_NEW]) +
                     POSITIVE_SIGNATURE[ALPHA_INDEX + 1:])

# 静态反汇编得到的全部调用点：call 的 rel32 必须落在下面的目标上。
CALL_SITES = (
    (0x5B09ED, FUNCTION_VA),        # 本地放置
    (0x6008D5, FUNCTION_VA),        # 接收路径
    (0x6085F6, FUNCTION_VA),        # 0x6085EE +0xE 非零分支
    (0x610D68, FUNCTION_VA),        # 本地放置
    (0x5FE923, CLEAR_FUNCTION_VA),  # 清除/还原
)


class Refusal(Exception):
    """基线或安全条件不满足时拒绝生成候选。"""


def sha256(body):
    return hashlib.sha256(body).hexdigest()


def read_sections(data):
    """校验 PE 头，返回 {va_start, vsize, raw_ptr, raw_size} 列表。"""
    if len(data) < 0x40 or data[:2] != b'MZ':
        raise Refusal('不是 PE 映像（缺少 MZ 头）')
    lfanew, = struct.unpack_from('<I', data, 0x3C)
    if lfanew + 0x18 > len(data) or data[lfanew:lfanew + 4] != b'PE\x00\x00':
        raise Refusal('不是 PE 映像（缺少 PE 签名）')
    machine, count = struct.unpack_from('<2H', data, lfanew + 4)
    if machine != 0x014C:
        raise Refusal('目标不是 i386 PE（machine=0x%04X）' % machine)
    optional = lfanew + 24
    magic, = struct.unpack_from('<H', data, optional)
    if magic != 0x010B:
        raise Refusal('目标不是 PE32 可执行映像（magic=0x%04X）' % magic)
    image_base, = struct.unpack_from('<I', data, optional + 28)
    if image_base != IMAGE_BASE:
        raise Refusal('异常 ImageBase 0x%08X' % image_base)
    table = optional + struct.unpack_from('<H', data, lfanew + 20)[0]
    if count == 0 or table + 40 * count > len(data):
        raise Refusal('区块表越界')
    sections = []
    for index in range(count):
        row = table + 40 * index
        vsize, va, raw_size, raw_ptr = struct.unpack_from('<4I', data, row + 8)
        if raw_ptr and raw_ptr + raw_size > len(data):
            raise Refusal('区块原始数据越界')
        sections.append((va, vsize, raw_ptr, raw_size))
    return sections


def file_offset(sections, va, length):
    """把 VA 映射为文件偏移；要求整段都落在该区块的原始数据内。"""
    rva = va - IMAGE_BASE
    for start, vsize, raw_ptr, raw_size in sections:
        if start <= rva < start + min(vsize, raw_size):
            delta = rva - start
            if delta + length > min(raw_size, vsize):
                raise Refusal('VA 0x%08X 未被文件数据完全承载' % va)
            return raw_ptr + delta
    raise Refusal('VA 0x%08X 不落在任何已映射区块' % va)


def verify_landing(data, expected):
    """核对绘制函数、相邻清除函数和五个调用点，返回不透明度的文件偏移。"""
    sections = read_sections(data)
    signature_at = file_offset(sections, FUNCTION_VA, len(POSITIVE_SIGNATURE))
    alpha_at = file_offset(sections, ALPHA_VA, 1)
    clear_at = file_offset(sections, CLEAR_FUNCTION_VA, len(CLEAR_SIGNATURE))
    if alpha_at != signature_at + ALPHA_INDEX:
        raise Refusal('0x5DF63F 与 0x5DF637 的映射不自洽')

    signature = POSITIVE_SIGNATURE if expected == ALPHA_OLD else PATCHED_SIGNATURE
    if data[signature_at:signature_at + len(signature)] != signature or data.count(signature) != 1:
        raise Refusal('透明道具糖泡的绘制签名与版本不符')
    if data[clear_at:clear_at + len(CLEAR_SIGNATURE)] != CLEAR_SIGNATURE or data.count(CLEAR_SIGNATURE) != 1:
        raise Refusal('0x5DF646 清除路径签名缺失、位移或不唯一')

    for call_va, target in CALL_SITES:
        at = file_offset(sections, call_va, 5)
        if data[at] != 0xE8:
            raise Refusal('调用点 0x%08X 不是近调用' % call_va)
        rel, = struct.unpack_from('<i', data, at + 1)
        called = call_va + 5 + rel
        if called != target:
            raise Refusal('调用点 0x%08X 目标漂移（0x%08X != 0x%08X）'
                          % (call_va, called, target))
    return alpha_at


def build(source):
    """内存构建候选；返回 (candidate, already_staged, alpha_offset)。"""
    if len(source) != EXPECTED_SIZE:
        raise Refusal('文件大小 %d 不是已审核的 %d' % (len(source), EXPECTED_SIZE))
    digest = sha256(source)
    if digest not in (ORIGINAL_SHA256, CANDIDATE_SHA256):
        raise Refusal('未知输入 SHA256：%s' % digest)

    original = digest == ORIGINAL_SHA256
    alpha_at = verify_landing(source, ALPHA_OLD if original else ALPHA_NEW)

    if original:
        body = bytearray(source)
        body[alpha_at] = ALPHA_NEW
        candidate = bytes(body)
    else:
        candidate = source

    produced = sha256(candidate)
    if produced != CANDIDATE_SHA256:
        raise Refusal('候选 SHA256 非预期：%s' % produced)
    return candidate, not original, alpha_at


def same_file(left, right):
    try:
        return os.path.samefile(left, right)
    except OSError:
        return Path(left).resolve() == Path(right).resolve()


def write_output(output, candidate):
    """独占写入独立输出；已存在同内容视为不变。返回 'created' / 'unchanged'。"""
    output = Path(output)
    if output.is_dir():
        raise Refusal('输出路径是目录：%s' % output)
    if output.exists():
        if output.read_bytes() != candidate:
            raise Refusal('输出已存在且内容不同，拒绝覆盖：%s' % output)
        return 'unchanged'
    output.parent.mkdir(parents=True, exist_ok=True)
    handle, temporary = tempfile.mkstemp(prefix=output.name + '.', suffix='.tmp',
                                         dir=str(output.parent))
    try:
        with os.fdopen(handle, 'wb') as stream:
            stream.write(candidate)
            stream.flush()
            os.fsync(stream.fileno())
        if Path(temporary).read_bytes() != candidate:
            raise Refusal('临时输出回读不一致')
        try:
            # Do not replace another writer's file between the existence check and publication.
            if os.name == 'nt':
                os.rename(temporary, output)
            else:
                os.link(temporary, output)
        except FileExistsError:
            if output.is_file() and output.read_bytes() == candidate:
                return 'unchanged'
            raise Refusal('另一个任务已写入不同的输出文件：%s' % output) from None
    finally:
        Path(temporary).unlink(missing_ok=True)
    if output.read_bytes() != candidate:
        raise Refusal('输出落盘后复核不一致：%s' % output)
    return 'created'


def main(argv=None):
    parser = argparse.ArgumentParser(
        description='把本地 1.4 透明道具糖泡的专属不透明度 0x40 定点改为 0x70。')
    parser.add_argument('source', metavar='ORIGINAL.exe', help='已审核的输入客户端')
    operation = parser.add_mutually_exclusive_group(required=True)
    operation.add_argument('--output', metavar='CANDIDATE.exe',
                        help='独立输出路径（不修改输入）')
    operation.add_argument('--check', action='store_true',
                        help='只校验是否已应用，不写任何文件')
    parser.add_argument('--json', action='store_true', help='输出机器可读结果')
    options = parser.parse_args(argv)

    source = Path(options.source)
    report = {'source': str(source), 'alpha_va': '0x%08X' % ALPHA_VA,
              'alpha_old': ALPHA_OLD, 'alpha_new': ALPHA_NEW,
              'expected_sha256': CANDIDATE_SHA256}
    try:
        if not source.is_file():
            raise Refusal('输入文件不存在：%s' % source)
        body = source.read_bytes()
        report['source_sha256'] = sha256(body)
        candidate, already, alpha_at = build(body)
        report['applied'] = already
        report['alpha_offset'] = '0x%X' % alpha_at

        if options.check:
            if not already:
                raise Refusal('输入仍是原版 0x40，--check 不通过')
            report['status'] = 'already-staged'
        else:
            target = Path(options.output)
            if same_file(source, target):
                raise Refusal('输出与输入是同一文件，拒绝就地修改')
            state = write_output(target, candidate)
            report['output'] = str(target)
            report['output_sha256'] = CANDIDATE_SHA256
            report['status'] = 'already-staged' if state == 'unchanged' else 'staged'
    except (Refusal, OSError) as error:
        report['status'] = 'refused'
        report['error'] = str(error)
        if options.json:
            print(json.dumps(report, ensure_ascii=False, indent=2))
        print('拒绝：%s' % error, file=sys.stderr)
        return 1

    if options.json:
        print(json.dumps(report, ensure_ascii=False, indent=2))
    else:
        print('%s  %s' % (report['status'], report.get('output', source)))
        print('input  sha256 %s' % report['source_sha256'])
        if 'output' in report:
            print('output sha256 %s' % report['output_sha256'])
        print('alpha 0x%02X -> 0x%02X @ VA 0x%08X（文件偏移 0x%X）'
              % (ALPHA_OLD, ALPHA_NEW, ALPHA_VA, alpha_at))
    return 0


if __name__ == '__main__':
    sys.exit(main())
