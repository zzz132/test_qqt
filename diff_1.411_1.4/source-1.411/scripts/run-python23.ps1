param(
    [Parameter(Mandatory=$true)][string]$PythonDll,
    [Parameter(Mandatory=$true)][string]$ScriptFile
)
$ErrorActionPreference = 'Stop'
if ([IntPtr]::Size -ne 4) { throw 'Run this helper using SysWOW64 Windows PowerShell (x86).' }
# Execute reviewed ASCII code in the original embedded interpreter, without
# loading the game, a native plugin, startup hooks, or user site packages.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class QQTPython23 {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern IntPtr LoadLibraryW(string name);
    [DllImport("kernel32.dll", CharSet=CharSet.Ansi)]
    static extern IntPtr GetProcAddress(IntPtr module, string name);
    [UnmanagedFunctionPointer(CallingConvention.Cdecl)] delegate void VoidCall();
    [UnmanagedFunctionPointer(CallingConvention.Cdecl)] delegate int RunCall([MarshalAs(UnmanagedType.LPStr)] string text);
    public static int Execute(string dll, string code) {
        IntPtr module = LoadLibraryW(dll);
        if (module == IntPtr.Zero) throw new Exception("Python DLL load error: " + Marshal.GetLastWin32Error());
        IntPtr flag = GetProcAddress(module, "Py_NoSiteFlag");
        if (flag == IntPtr.Zero) throw new Exception("Python no-site flag missing");
        Marshal.WriteInt32(flag, 1);
        VoidCall init = (VoidCall)Marshal.GetDelegateForFunctionPointer(GetProcAddress(module,"Py_Initialize"),typeof(VoidCall));
        VoidCall done = (VoidCall)Marshal.GetDelegateForFunctionPointer(GetProcAddress(module,"Py_Finalize"),typeof(VoidCall));
        RunCall run = (RunCall)Marshal.GetDelegateForFunctionPointer(GetProcAddress(module,"PyRun_SimpleString"),typeof(RunCall));
        init();
        try { return run(code); } finally { done(); }
    }
}
'@
$scriptPath = [IO.Path]::GetFullPath($ScriptFile)
$bytes = [IO.File]::ReadAllBytes($scriptPath)
foreach ($value in $bytes) { if ($value -gt 127) { throw 'Python 2.3 helper scripts must be ASCII escaped.' } }
$result = [QQTPython23]::Execute([IO.Path]::GetFullPath($PythonDll), [Text.Encoding]::ASCII.GetString($bytes))
if ($result -ne 0) { exit 1 }
