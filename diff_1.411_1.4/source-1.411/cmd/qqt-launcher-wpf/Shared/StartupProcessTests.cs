// Standalone fixture only. Compile with CoreProtocol.cs and LauncherCoreClient.cs.
// It copies this dummy controller into a new temporary directory; never loads
// or launches Client.exe, native game modules, or an installed game directory.
using System;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using System.Runtime.InteropServices;
using QQTang.Launcher.Wpf;

internal static class StartupProcessTests
{
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] private struct StartupInfo
    {
        public uint Size; public string Reserved, Desktop, Title;
        public uint X, Y, Width, Height, XChars, YChars, Fill, Flags;
        public ushort ShowWindow, ReservedSize; public IntPtr ReservedBytes, Input, Output, Error;
    }
    [StructLayout(LayoutKind.Sequential)] private struct ProcessInfo { public IntPtr Process, Thread; public uint PID, TID; }
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] private static extern bool CreateProcess(string app, System.Text.StringBuilder command, IntPtr pa, IntPtr ta, bool inherit, uint flags, IntPtr env, string cwd, ref StartupInfo startup, out ProcessInfo info);
    [DllImport("kernel32.dll")] private static extern bool CloseHandle(IntPtr handle);
    private sealed class ProgressSink : IProgress<StartupProgress>
    {
        public int Count;
        public void Report(StartupProgress value) { if (value.stage == "inspection" && value.@checked == 2 && value.total == 3) Interlocked.Increment(ref Count); }
    }
    private static string Argument(string[] args, string key)
    {
        int i = Array.IndexOf(args, key); return i >= 0 && i + 1 < args.Length ? args[i + 1] : "";
    }
    private static int Main(string[] args)
    {
        if (args.Length > 0 && args[0] == "--child") { Thread.Sleep(30000); return 0; }
        if (args.Contains("-action")) return Controller(args);
        try { Run().GetAwaiter().GetResult(); Console.WriteLine("startup process success/failure/cancel/timeout/retry: PASS"); return 0; }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 1; }
    }
    private static int Controller(string[] args)
    {
        string root = Argument(args, "-root"), ready = Argument(args, "-startup-ready"), cancel = Argument(args, "-startup-cancel");
        string mode = Argument(args, "-fixture-mode");
        var timer = Stopwatch.StartNew();
        while (!File.Exists(ready)) { if (timer.Elapsed.TotalSeconds > 5) return 2; Thread.Sleep(10); }
        // Match Go's explicit stdio inheritance. The game creation path itself
        // also uses CreateProcess(..., inheritHandles=false).
        var startup = new StartupInfo { Size = (uint)Marshal.SizeOf(typeof(StartupInfo)) };
        ProcessInfo child;
        string self = Process.GetCurrentProcess().MainModule.FileName;
        if (!CreateProcess(self, new System.Text.StringBuilder("\"" + self + "\" --child"), IntPtr.Zero, IntPtr.Zero, mode == "pipe-leak", 0x08000000, IntPtr.Zero, root, ref startup, out child)) return 3;
        CloseHandle(child.Process); CloseHandle(child.Thread);
        File.WriteAllText(Path.Combine(root, "child.pid"), child.PID.ToString());
        Console.Error.WriteLine("QQT_STARTUP_PROGRESS {\"stage\":\"inspection\",\"message\":\"checking\",\"checked\":2,\"total\":3,\"discovering\":false}");
        if (mode == "cancel") { while (!File.Exists(cancel)) Thread.Sleep(10); }
        if (mode == "timeout") Thread.Sleep(30000);
        Console.WriteLine(mode == "success" ? "{\"ok\":true}" : "{\"ok\":false,\"message\":\"fixture failure\"}");
        return 0;
    }
    private static bool Alive(int pid) { try { using (var p = Process.GetProcessById(pid)) return !p.HasExited; } catch (ArgumentException) { return false; } }
    private static async Task Run()
    {
        string root = Path.Combine(Path.GetTempPath(), "qqt-startup-fixture-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(Path.Combine(root, "runtime", "bin"));
        File.Copy(Process.GetCurrentProcess().MainModule.FileName, Path.Combine(root, "runtime", "bin", "qqt-launcher-core.exe"));
        var core = new LauncherCoreClient(root);
        foreach (var mode in new[] { "failure", "success", "cancel", "timeout", "pipe-leak", "success" })
        {
            File.Delete(Path.Combine(root, "child.pid"));
            var progress = new ProgressSink();
            using (var cancellation = new CancellationTokenSource())
            {
                var call = core.CallAsync(new[] { "-action", "start-client", "-fixture-mode", mode }, null,
                    mode == "timeout" ? TimeSpan.FromSeconds(1) : TimeSpan.FromSeconds(15), cancellation.Token, progress);
                var timer = Stopwatch.StartNew();
                while (!File.Exists(Path.Combine(root, "child.pid"))) { if (timer.Elapsed.TotalSeconds > 5) throw new Exception("fixture child never started"); await Task.Delay(10); }
                int pid = Int32.Parse(File.ReadAllText(Path.Combine(root, "child.pid")));
                try
                {
                    if (mode == "cancel") cancellation.Cancel();
                    bool cancelled = false;
                    CoreCallResult result = null;
                    try { result = await call; } catch (OperationCanceledException) { cancelled = true; }
                    if ((mode == "cancel") != cancelled) throw new Exception("incorrect cancellation result");
                    if (result != null && result.Succeeded != (mode == "success")) throw new Exception("incorrect startup result: " + result.Error);
                    for (int i = 0; i < 100 && mode != "success" && Alive(pid); ++i) await Task.Delay(10);
                    if (Alive(pid) != (mode == "success")) throw new Exception("child ownership mismatch: " + mode);
                    if (mode != "cancel" && progress.Count != 1) throw new Exception("structured progress not consumed");
                }
                finally { if (Alive(pid)) { using (var child = Process.GetProcessById(pid)) { child.Kill(); child.WaitForExit(); } } }
            }
        }
        // Only remove the exact files created by this fixture, never a game tree.
        File.Delete(Path.Combine(root, "child.pid"));
        File.Delete(core.CorePath);
        Directory.Delete(Path.Combine(root, "runtime", "bin")); Directory.Delete(Path.Combine(root, "runtime")); Directory.Delete(root);
    }
}
