"""Isolated startup inspection of the repaired local client; no login or clicks."""
import ctypes as C
from ctypes import wintypes as W
from pathlib import Path
import subprocess
import time
import sys

root=Path(r'E:\用户数据\森\Downloads\QQTang-Local\runtime\client-patched')
u=C.WinDLL('user32',use_last_error=True)
u.GetWindowThreadProcessId.argtypes=[W.HWND,C.POINTER(W.DWORD)]
u.GetWindowTextW.argtypes=[W.HWND,W.LPWSTR,C.c_int]
u.GetClassNameW.argtypes=[W.HWND,W.LPWSTR,C.c_int]
u.GetClientRect.argtypes=[W.HWND,C.POINTER(W.RECT)]
u.PostMessageW.argtypes=[W.HWND,W.UINT,W.WPARAM,W.LPARAM]
callback=C.WINFUNCTYPE(W.BOOL,W.HWND,W.LPARAM)
startup=subprocess.STARTUPINFO();startup.dwFlags=subprocess.STARTF_USESHOWWINDOW;startup.wShowWindow=0
process=subprocess.Popen([str(root/'Client.exe')],cwd=root,startupinfo=startup)
windows=[]; texts=[]; main_found=False
dialog_texts=[]
@callback
def child(hwnd,unused):
    buffer=C.create_unicode_buffer(512);u.GetWindowTextW(hwnd,buffer,len(buffer))
    if buffer.value:texts.append(buffer.value)
    return True
@callback
def enum(hwnd,unused):
    global main_found
    pid=W.DWORD();u.GetWindowThreadProcessId(hwnd,C.byref(pid))
    if pid.value==process.pid:
        windows.append(hwnd)
        cls=C.create_unicode_buffer(256);u.GetClassNameW(hwnd,cls,len(cls))
        rect=W.RECT();u.GetClientRect(hwnd,C.byref(rect))
        if rect.right>=800 and rect.bottom>=600 and cls.value!='#32770':main_found=True
        print('window',cls.value,rect.right,rect.bottom,flush=True)
        start=len(texts)
        child(hwnd,0);u.EnumChildWindows(hwnd,child,0)
        if cls.value=='#32770':dialog_texts.extend(texts[start:])
    return True
try:
    time.sleep(7)
    u.EnumWindows(enum,0)
    damaged=any('文件被损坏' in text or '文件损坏' in text for text in texts)
    print('running:',process.poll() is None,'main_window:',main_found,'damaged_dialog:',damaged,flush=True)
    print('dialog text:',repr(dialog_texts),flush=True)
    assert process.poll() is None and main_found and not damaged
    if any('D3DERR_NOTAVAILABLE' in text for text in dialog_texts):
        print('BLOCKED: remote environment cannot create Direct3D device; not a login PASS',flush=True)
        sys.exit(2)
    assert not dialog_texts, 'Unexpected startup dialog'
finally:
    for hwnd in windows:u.PostMessageW(hwnd,0x10,0,0)
    try:process.wait(timeout=5)
    except subprocess.TimeoutExpired:process.terminate();process.wait()
