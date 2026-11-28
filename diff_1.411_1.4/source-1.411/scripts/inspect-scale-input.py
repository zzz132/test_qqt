"""Launch one disposable diagnostic client; inspect only window/input state."""
import ctypes as C
from ctypes import wintypes as W
from pathlib import Path
import struct
import subprocess
import time

root=Path(r'E:\用户数据\森\Downloads\9月15日最新客户端\runtime\client-patched')
startup=subprocess.STARTUPINFO(); startup.dwFlags=subprocess.STARTF_USESHOWWINDOW; startup.wShowWindow=0
p=subprocess.Popen([str(root/'Client.exe')],cwd=root,startupinfo=startup)
k=C.WinDLL('kernel32',use_last_error=True); u=C.WinDLL('user32',use_last_error=True)
k.OpenProcess.argtypes=[W.DWORD,W.BOOL,W.DWORD]; k.OpenProcess.restype=W.HANDLE
k.ReadProcessMemory.argtypes=[W.HANDLE,C.c_void_p,C.c_void_p,C.c_size_t,C.POINTER(C.c_size_t)]
k.CloseHandle.argtypes=[W.HANDLE]
u.GetPropW.argtypes=[W.HWND,W.LPCWSTR]; u.GetPropW.restype=W.HANDLE
u.GetClientRect.argtypes=[W.HWND,C.POINTER(W.RECT)]
u.GetWindowThreadProcessId.argtypes=[W.HWND,C.POINTER(W.DWORD)]
u.PostMessageW.argtypes=[W.HWND,W.UINT,W.WPARAM,W.LPARAM]
handle=k.OpenProcess(0x410,False,p.pid)
def read(address,size):
    data=C.create_string_buffer(size); count=C.c_size_t()
    if not k.ReadProcessMemory(handle,address,data,size,C.byref(count)): return b''
    return data.raw[:count.value]
windows=[]
callback=C.WINFUNCTYPE(W.BOOL,W.HWND,W.LPARAM)
@callback
def enum(hwnd,unused):
    pid=W.DWORD(); u.GetWindowThreadProcessId(hwnd,C.byref(pid))
    if pid.value==p.pid:
        prop=u.GetPropW(hwnd,'QQTang.ClearScale.Window.v1'); rect=W.RECT();u.GetClientRect(hwnd,C.byref(rect))
        windows.append(hwnd)
        print('WINDOW',hex(hwnd),'SIZE',rect.right,rect.bottom,'STATE',hex(prop or 0),'DATA',read(prop,28).hex() if prop else '',flush=True)
    return True
try:
    time.sleep(6)
    print('PID',p.pid,'EXIT',p.poll(),'IAT',read(0x8624e8,4).hex(),'CALL',read(0x4361bd,6).hex(),flush=True)
    u.EnumWindows(enum,0)
finally:
    for hwnd in windows: u.PostMessageW(hwnd,0x10,0,0)
    try:p.wait(timeout=5)
    except subprocess.TimeoutExpired:p.terminate();p.wait()
    if handle:k.CloseHandle(handle)
