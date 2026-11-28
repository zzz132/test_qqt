#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""QQ堂正式 Go 服务端二进制：婚姻/亲密度探险勇气加成 75% -> 7.5% 的离线补丁器。

严格限定输入为已审核 SHA256 的 production-current-qqt-server-local.exe。
只改写以下两处，均为 applyAdventurePetCourageBonus 内婚姻奖励的 /100：
  1) VA 0x140a1324d 处 MOVQ 的 8 字节 magic 立即数
       0xa3d70a3d70a3d70b -> 0x83126e978d4fdf3c
  2) VA 0x140a1325b 处 SHRQ 的 1 字节移位量
       0x05 -> 0x08
等价于把该处 uint64 除法由 /100 改为 /1000，其余字节、长度、布局、
家庭表、装备/赛事/员工等其它奖励逻辑全部保持原样。

安全约束：
  - 拒绝 SHA256 不符的输入；
  - 拒绝 PE32+/amd64/ImageBase/区块边界/函数展开范围/旧字节/旧表任一不符；
  - 拒绝带 Authenticode 证书表的输入；
  - 拒绝原地修改和已存在的输出文件；
  - 仅在全部校验通过后，以独占方式创建输出；
  - 写入后重新读取输出，逐字节核对仅有两处允许差异。

用法：
  python scripts/patch-formal-server-marriage-courage-tenth.py --input <正式exe> --output <新exe>
  python scripts/patch-formal-server-marriage-courage-tenth.py --input ... --output ... --json
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import struct
import sys

EXPECTED_SHA256 = "aa7a275547313de21fb3bd45eb3fdf59dff550f3e7a0becbec9b936120d9b84b"
EXPECTED_SIZE = 45492224
IMAGE_BASE = 0x140000000

FUNCTION_VA = 0x140A11960
FUNCTION_PDATA_LEN = 8613   # .pdata 实际展开范围 0x140a11960..0x140a13b05
FUNCTION_NM_LEN = 8640      # Root 记录符号大小，含末尾 INT3 对齐

FUNCTION_START_OLD = bytes.fromhex(
    "4c8da42430f4ffff"
    "4d3b6610"
    "0f8634210000"
    "55"
    "4889e5"
    "4881ec480c0000"
)

MARRIAGE_BLOCK_VA = 0x140A1322F
MARRIAGE_BLOCK_OLD = bytes.fromhex(
    "8b10"
    "448b8424a4030000"
    "448b8c24c0020000"
    "4589c9"
    "490fafd1"
    "48d1ea"
    "48b80bd7a3703d0ad7a3"
    "48f7e2"
    "48c1ea05"
    "4c01ca"
    "448b8c24a8020000"
    "4589c9"
    "4c898c2430030000"
    "448b8c24a4020000"
    "4589c9"
    "4c898c2420030000"
    "bbffffffff"
    "4839d3"
    "480f47da"
)

PATCH_IMM_VA = 0x140A1324D
PATCH_IMM_OLD = bytes.fromhex("0bd7a3703d0ad7a3")
PATCH_IMM_NEW = bytes.fromhex("3cdf4f8d976e1283")  # 0x83126e978d4fdf3c

PATCH_SHIFT_VA = 0x140A1325B
PATCH_SHIFT_OLD = b"\x05"
PATCH_SHIFT_NEW = b"\x08"

MARRIAGE_TABLE_VA = 0x141570660
MARRIAGE_TABLE = [0, 8, 10, 12, 15, 18, 21, 24, 28, 32, 36, 40, 48, 60, 75]


class Refusal(Exception):
    """任何基线或安全条件不满足时拒绝生成候选。"""


class PE:
    def __init__(self, data: bytes):
        self.data = data
        if len(data) < 0x40 or data[:2] != b"MZ":
            raise Refusal("输入不是 MZ/PE 文件")
        self.e_lfanew = self.u32(0x3C)
        if self.e_lfanew + 0x108 > len(data):
            raise Refusal("e_lfanew 越界")
        if data[self.e_lfanew:self.e_lfanew + 4] != b"PE\0\0":
            raise Refusal("缺少 PE 签名")
        coff = self.e_lfanew + 4
        self.machine = self.u16(coff)
        self.nsections = self.u16(coff + 2)
        self.opt_size = self.u16(coff + 16)
        self.characteristics = self.u16(coff + 18)
        self.opt = coff + 20
        self.magic = self.u16(self.opt)
        if self.magic != 0x20B:
            raise Refusal("Optional Header 不是 PE32+")
        self.image_base = self.u64(self.opt + 24)
        self.checksum = self.u32(self.opt + 64)
        self.size_of_headers = self.u32(self.opt + 60)
        self.number_of_rva_and_sizes = self.u32(self.opt + 108)
        if self.number_of_rva_and_sizes < 5:
            raise Refusal("DataDirectory 数量不足 5")
        self.dirs = []
        dd = self.opt + 112
        for i in range(self.number_of_rva_and_sizes):
            if dd + 8 * i + 8 > len(data):
                raise Refusal("DataDirectory 越界")
            self.dirs.append((self.u32(dd + 8 * i), self.u32(dd + 8 * i + 4)))
        if self.machine != 0x8664:
            raise Refusal(f"Machine 不是 amd64: {self.machine:#x}")
        if self.image_base != IMAGE_BASE:
            raise Refusal(f"ImageBase 不是 {IMAGE_BASE:#x}: {self.image_base:#x}")
        self.sections = []
        sec = self.opt + self.opt_size
        for i in range(self.nsections):
            off = sec + 40 * i
            if off + 40 > len(data):
                raise Refusal("区块表越界")
            name = data[off:off + 8].rstrip(b"\0").decode("ascii", "replace")
            self.sections.append(dict(
                index=i,
                name=name,
                virtual_size=self.u32(off + 8),
                virtual_address=self.u32(off + 12),
                raw_size=self.u32(off + 16),
                raw_pointer=self.u32(off + 20),
                characteristics=self.u32(off + 36),
            ))

    def u16(self, off):
        return struct.unpack_from("<H", self.data, off)[0]

    def u32(self, off):
        return struct.unpack_from("<I", self.data, off)[0]

    def u64(self, off):
        return struct.unpack_from("<Q", self.data, off)[0]

    def map_va(self, va: int, size: int = 1):
        rva = va - self.image_base
        for s in self.sections:
            if s["virtual_address"] <= rva < s["virtual_address"] + s["virtual_size"]:
                delta = rva - s["virtual_address"]
                if delta + size > s["raw_size"]:
                    raise Refusal(
                        f"VA {va:#x} 超出区块 {s['name']} 的原始数据范围"
                    )
                return s["raw_pointer"] + delta, s
        raise Refusal(f"VA {va:#x} 不在任何区块的虚拟范围内")

    def read_va(self, va: int, size: int):
        off, s = self.map_va(va, size)
        return self.data[off:off + size], off, s


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def validate_baseline(data: bytes):
    if len(data) != EXPECTED_SIZE:
        raise Refusal(f"文件大小不符: {len(data)} != {EXPECTED_SIZE}")
    digest = sha256(data)
    if digest != EXPECTED_SHA256:
        raise Refusal(f"完整 SHA256 不符: {digest}")
    pe = PE(data)

    # Authenticode / 证书表必须不存在；任何签名都不能被本补丁保持有效。
    cert_va, cert_size = pe.dirs[4]
    if cert_va != 0 or cert_size != 0:
        raise Refusal(f"检测到 Authenticode 证书表: RVA={cert_va:#x} size={cert_size:#x}")

    # .pdata 必须能把该函数界定为已知展开范围。
    pdata_rva, pdata_size = pe.dirs[3]
    if not pdata_rva or not pdata_size:
        raise Refusal("缺少异常目录 / .pdata，无法确认函数边界")
    pdata_off, _ = pe.map_va(pe.image_base + pdata_rva, pdata_size)
    fn_rva = FUNCTION_VA - pe.image_base
    hit = None
    for i in range(pdata_size // 12):
        begin, end, unwind = struct.unpack_from("<III", data, pdata_off + 12 * i)
        if begin == fn_rva:
            hit = (i, begin, end, unwind)
            break
    if hit is None:
        raise Refusal("异常目录中找不到 applyAdventurePetCourageBonus 起点")
    _, begin, end, _ = hit
    if end - begin != FUNCTION_PDATA_LEN:
        raise Refusal(
            f"函数 .pdata 展开长度不符: {end - begin} != {FUNCTION_PDATA_LEN}"
        )

    # 函数整体与全部补丁点都要落在同一个可执行代码区块内。
    fn_off, fn_sec = pe.map_va(FUNCTION_VA, FUNCTION_NM_LEN)
    if not (fn_sec["characteristics"] & 0x00000020):
        raise Refusal("函数所在区块不是代码段")
    if not (fn_sec["characteristics"] & 0x20000000):
        raise Refusal("函数所在区块不可执行")

    def check_site(va: int, size: int):
        off, sec = pe.map_va(va, size)
        if sec["index"] != fn_sec["index"]:
            raise Refusal(f"补丁点 {va:#x} 不在函数所在代码区块")
        if not (sec["characteristics"] & 0x00000020):
            raise Refusal(f"补丁点 {va:#x} 所在区块不是代码段")
        if not (sec["characteristics"] & 0x20000000):
            raise Refusal(f"补丁点 {va:#x} 所在区块不可执行")
        if not (fn_off <= off and off + size <= fn_off + FUNCTION_NM_LEN):
            raise Refusal(f"补丁点 {va:#x} 不在函数符号范围内")
        return off, sec

    imm_off, imm_sec = check_site(PATCH_IMM_VA, len(PATCH_IMM_OLD))
    shift_off, shift_sec = check_site(PATCH_SHIFT_VA, len(PATCH_SHIFT_OLD))
    block_off, block_sec = check_site(MARRIAGE_BLOCK_VA, len(MARRIAGE_BLOCK_OLD))
    if imm_sec["index"] != shift_sec["index"] or imm_sec["index"] != block_sec["index"]:
        raise Refusal("补丁点跨越不同区块")
    if not (block_off <= imm_off and imm_off + len(PATCH_IMM_OLD)
            <= block_off + len(MARRIAGE_BLOCK_OLD)):
        raise Refusal("立即数补丁点不在已核对的婚姻算术片段内")
    if not (block_off <= shift_off and shift_off + len(PATCH_SHIFT_OLD)
            <= block_off + len(MARRIAGE_BLOCK_OLD)):
        raise Refusal("移位补丁点不在已核对的婚姻算术片段内")

    # 函数起点、婚姻算术片段、两个补丁点的旧字节必须逐字节一致。
    start, start_off, _ = pe.read_va(FUNCTION_VA, len(FUNCTION_START_OLD))
    if start != FUNCTION_START_OLD:
        raise Refusal(f"函数起点旧字节不符: {start.hex()}")
    block, _, _ = pe.read_va(MARRIAGE_BLOCK_VA, len(MARRIAGE_BLOCK_OLD))
    if block != MARRIAGE_BLOCK_OLD:
        raise Refusal("婚姻算术片段旧字节不符")
    imm, _, _ = pe.read_va(PATCH_IMM_VA, len(PATCH_IMM_OLD))
    if imm != PATCH_IMM_OLD:
        raise Refusal(f"婚姻 magic 旧字节不符: {imm.hex()}")
    shift, _, _ = pe.read_va(PATCH_SHIFT_VA, len(PATCH_SHIFT_OLD))
    if shift != PATCH_SHIFT_OLD:
        raise Refusal(f"婚姻移位旧字节不符: {shift.hex()}")

    # 婚姻表前 15 项必须完全一致；Go 链接器把该全局数组放在 .data，
    # 因此只要求是已初始化的数据区块，不要求该区块只读。
    table, table_off, table_sec = pe.read_va(
        MARRIAGE_TABLE_VA, 4 * len(MARRIAGE_TABLE)
    )
    values = list(struct.unpack("<%dI" % len(MARRIAGE_TABLE), table))
    if values != MARRIAGE_TABLE:
        raise Refusal(f"婚姻表前 15 项不符: {values}")
    if not (table_sec["characteristics"] & 0x00000040):
        raise Refusal("婚姻表所在区块不是已初始化数据")
    if table_sec["characteristics"] & 0x20000000:
        raise Refusal("婚姻表所在区块可执行，基线不符")

    # 新字节必须是预期的两次替换，且两处不重叠。
    if PATCH_IMM_NEW == PATCH_IMM_OLD or PATCH_SHIFT_NEW == PATCH_SHIFT_OLD:
        raise Refusal("内部错误: 补丁新值未变化")
    if not (imm_off + len(PATCH_IMM_OLD) <= shift_off
            or shift_off + len(PATCH_SHIFT_OLD) <= imm_off):
        raise Refusal("内部错误: 两个补丁区间重叠")

    return dict(
        pe=pe,
        sha256=digest,
        size=len(data),
        function_start_off=start_off,
        function_pdata=(begin, end),
        block_off=block_off,
        imm_off=imm_off,
        shift_off=shift_off,
        table_off=table_off,
        table_values=values,
    )


def same_path(a: str, b: str) -> bool:
    try:
        return os.path.samefile(a, b)
    except (FileNotFoundError, OSError):
        return os.path.normcase(os.path.realpath(a)) == os.path.normcase(os.path.realpath(b))


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(
        description="QQ堂正式 Go 服务端：婚姻/亲密度探险勇气加成 75% -> 7.5% 离线补丁"
    )
    parser.add_argument("--input", required=True, help="已审核的正式 Go exe（只读）")
    parser.add_argument("--output", required=True, help="新候选 exe（必须不存在）")
    parser.add_argument("--json", action="store_true", help="输出 JSON 摘要")
    args = parser.parse_args(argv)

    try:
        if same_path(args.input, args.output):
            raise Refusal("拒绝原地修改：--input 与 --output 指向同一文件")
        if os.path.lexists(args.output):
            raise Refusal(f"拒绝覆盖已存在的输出: {args.output}")
        parent = os.path.dirname(os.path.abspath(args.output))
        if not os.path.isdir(parent):
            raise Refusal(f"输出目录不存在: {parent}")

        try:
            with open(args.input, "rb") as f:
                data = f.read()
        except OSError as exc:
            raise Refusal(f"无法读取输入: {exc}")
        info = validate_baseline(data)

        patched = bytearray(data)
        patched[info["imm_off"]:info["imm_off"] + len(PATCH_IMM_OLD)] = PATCH_IMM_NEW
        patched[info["shift_off"]:info["shift_off"] + len(PATCH_SHIFT_OLD)] = PATCH_SHIFT_NEW
        patched = bytes(patched)

        # 在写盘之前先在内存中核对：只有 9 个允许的字节不同。
        allowed = set(range(info["imm_off"], info["imm_off"] + len(PATCH_IMM_OLD)))
        allowed |= set(range(info["shift_off"], info["shift_off"] + len(PATCH_SHIFT_OLD)))
        diffs = [i for i, (x, y) in enumerate(zip(data, patched)) if x != y]
        if sorted(diffs) != sorted(allowed):
            raise Refusal(f"内部错误: 内存差异不是预期的 9 字节: {diffs[:20]}")
        if len(patched) != len(data):
            raise Refusal("内部错误: 输出长度改变")

        # 独占创建，任何已存在文件（包括竞态出现）都不会被覆盖。
        try:
            fd = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0), 0o644)
        except FileExistsError:
            raise Refusal(f"拒绝覆盖已存在的输出: {args.output}")
        try:
            with os.fdopen(fd, "wb") as f:
                f.write(patched)
                f.flush()
                os.fsync(f.fileno())
        except BaseException:
            try:
                os.unlink(args.output)
            except OSError:
                pass
            raise

        # 写后重新读取，独立核对完整文件与差异集合。
        with open(args.output, "rb") as f:
            written = f.read()
        written_sha = sha256(written)
        if len(written) != len(data):
            raise Refusal("写后核对失败: 文件长度改变")
        written_diffs = [i for i, (x, y) in enumerate(zip(data, written)) if x != y]
        if sorted(written_diffs) != sorted(allowed):
            raise Refusal(f"写后核对失败: 差异字节异常: {written_diffs[:20]}")
        if written[info["imm_off"]:info["imm_off"] + 8] != PATCH_IMM_NEW:
            raise Refusal("写后核对失败: magic 新字节不符")
        if written[info["shift_off"]:info["shift_off"] + 1] != PATCH_SHIFT_NEW:
            raise Refusal("写后核对失败: shift 新字节不符")
        # 复核所有未允许区域之外的锚点未被破坏。
        written_pe = PE(written)
        wstart, _, _ = written_pe.read_va(FUNCTION_VA, len(FUNCTION_START_OLD))
        wblock, _, _ = written_pe.read_va(MARRIAGE_BLOCK_VA, len(MARRIAGE_BLOCK_OLD))
        wtable, _, _ = written_pe.read_va(MARRIAGE_TABLE_VA, 4 * len(MARRIAGE_TABLE))
        if wstart != FUNCTION_START_OLD:
            raise Refusal("写后核对失败: 函数起点被破坏")
        if wtable != table_bytes(MARRIAGE_TABLE):
            raise Refusal("写后核对失败: 婚姻表被破坏")
        expected_block = bytearray(MARRIAGE_BLOCK_OLD)
        expected_block[PATCH_IMM_VA - MARRIAGE_BLOCK_VA:
                       PATCH_IMM_VA - MARRIAGE_BLOCK_VA + 8] = PATCH_IMM_NEW
        expected_block[PATCH_SHIFT_VA - MARRIAGE_BLOCK_VA:
                       PATCH_SHIFT_VA - MARRIAGE_BLOCK_VA + 1] = PATCH_SHIFT_NEW
        if wblock != bytes(expected_block):
            raise Refusal("写后核对失败: 婚姻算术片段不是唯一预期变化")

        result = {
            "input": os.path.abspath(args.input),
            "input_size": len(data),
            "input_sha256": info["sha256"],
            "output": os.path.abspath(args.output),
            "output_size": len(written),
            "output_sha256": written_sha,
            "image_base": pe_hex(IMAGE_BASE),
            "function_va": pe_hex(FUNCTION_VA),
            "function_pdata": [pe_hex(IMAGE_BASE + info["function_pdata"][0]),
                               pe_hex(IMAGE_BASE + info["function_pdata"][1])],
            "function_symbol_size_root_nm": FUNCTION_NM_LEN,
            "patches": [
                {
                    "va": pe_hex(PATCH_IMM_VA),
                    "file_offset": pe_hex(info["imm_off"]),
                    "old": PATCH_IMM_OLD.hex(),
                    "new": PATCH_IMM_NEW.hex(),
                    "old_u64": pe_hex(int.from_bytes(PATCH_IMM_OLD, "little")),
                    "new_u64": pe_hex(int.from_bytes(PATCH_IMM_NEW, "little")),
                    "why": "婚姻奖励除法 magic：/100 改为 /1000",
                },
                {
                    "va": pe_hex(PATCH_SHIFT_VA),
                    "file_offset": pe_hex(info["shift_off"]),
                    "old": PATCH_SHIFT_OLD.hex(),
                    "new": PATCH_SHIFT_NEW.hex(),
                    "why": "婚姻奖励除法右移：5 改为 8",
                },
            ],
            "diff_offsets": [pe_hex(i) for i in sorted(written_diffs)],
            "diff_count": len(written_diffs),
            "marriage_table": info["table_values"],
            "marriage_table_file_offset": pe_hex(info["table_off"]),
            "authenticode": "absent",
            "pe_checksum_before": pe_hex(info["pe"].checksum),
            "pe_checksum_after": pe_hex(written_pe.checksum),
            "note": "离线候选；未运行真实游戏/服务端结算验收。",
        }
        if args.json:
            print(json.dumps(result, ensure_ascii=False, indent=2))
        else:
            print("OK 生成离线候选")
            print(f"input : {result['input']}")
            print(f"        size={result['input_size']} sha256={result['input_sha256']}")
            print(f"output: {result['output']}")
            print(f"        size={result['output_size']} sha256={result['output_sha256']}")
            for p in result["patches"]:
                print(f"  {p['va']} file+{p['file_offset']}: {p['old']} -> {p['new']}  ({p['why']})")
            print(f"diff_count: {result['diff_count']}")
        return 0
    except Refusal as exc:
        print(f"REFUSED: {exc}", file=sys.stderr)
        return 1


def table_bytes(values) -> bytes:
    return struct.pack("<%dI" % len(values), *values)


def pe_hex(value: int) -> str:
    return f"0x{value:x}"


if __name__ == "__main__":
    raise SystemExit(main())
