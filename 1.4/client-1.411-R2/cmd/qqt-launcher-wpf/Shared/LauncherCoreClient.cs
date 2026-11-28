using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.ComponentModel;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;

namespace QQTang.Launcher.Wpf
{
    internal sealed class LauncherCoreClient
    {
        private readonly JavaScriptSerializer serializer = new JavaScriptSerializer();

        public LauncherCoreClient(string root)
        {
            if (String.IsNullOrWhiteSpace(root)) throw new ArgumentException("启动目录不能为空。", "root");
            Root = Path.GetFullPath(root.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar));
            CorePath = Path.Combine(Root, "runtime", "bin", "qqt-launcher-core.exe");
        }

        public string Root { get; private set; }
        public string CorePath { get; private set; }
        public string DiagnosticPath { get { return Path.Combine(Root, "runtime", "logs", "launcher-ui.log"); } }
        public bool IsAvailable { get { return File.Exists(CorePath); } }

        public async Task<CoreCallResult> CallAsync(
            IEnumerable<string> arguments,
            string standardInput,
            TimeSpan timeout,
            CancellationToken cancellationToken,
            IProgress<StartupProgress> progress = null)
        {
            string markerDirectory = null;
            StartupProcessJob job = null;
            try
            {
                var requested = (arguments ?? Enumerable.Empty<string>()).ToArray();
                bool startup = requested.Contains("start-client");
                if (startup)
                {
                    markerDirectory = Path.Combine(Path.GetTempPath(), "qqt-start-" + Guid.NewGuid().ToString("N"));
                    Directory.CreateDirectory(markerDirectory);
                    job = new StartupProcessJob();
                    requested = requested.Concat(new[] { "-startup-progress", "-startup-cancel", Path.Combine(markerDirectory, "cancel"), "-startup-ready", Path.Combine(markerDirectory, "ready") }).ToArray();
                }
                cancellationToken.ThrowIfCancellationRequested();
                var allArguments = new[] { "-root", Root }.Concat(requested);
                var startInfo = new ProcessStartInfo
                {
                    FileName = CorePath,
                    WorkingDirectory = Root,
                    UseShellExecute = false,
                    CreateNoWindow = true,
                    RedirectStandardOutput = true,
                    RedirectStandardError = true,
                    RedirectStandardInput = standardInput != null,
                    StandardOutputEncoding = Encoding.UTF8,
                    StandardErrorEncoding = Encoding.UTF8,
                    Arguments = String.Join(" ", allArguments.Select(QuoteWindowsArgument))
                };

                using (var process = new Process { StartInfo = startInfo })
                {
                    if (!process.Start()) return Failure("无法启动本地控制器。");
                    if (job != null)
                    {
                        try { job.Assign(process); File.WriteAllText(Path.Combine(markerDirectory, "ready"), "ready"); }
                        catch { TryKill(process); throw; }
                    }
                    var stdoutTask = process.StandardOutput.ReadToEndAsync();
                    var stderrTask = ReadErrorAsync(process.StandardError, progress);
                    if (standardInput != null)
                    {
                        await process.StandardInput.WriteAsync(standardInput).ConfigureAwait(false);
                        process.StandardInput.Close();
                    }

                    var exitTask = Task.Run(() =>
                    {
                        process.WaitForExit();
                        return process.ExitCode;
                    });
                    var delayTask = Task.Delay(timeout, cancellationToken);
                    var completed = await Task.WhenAny(exitTask, delayTask).ConfigureAwait(false);
                    if (completed != exitTask)
                    {
                        if (markerDirectory != null)
                        {
                            File.WriteAllText(Path.Combine(markerDirectory, "cancel"), "cancel");
                            await Task.WhenAny(exitTask, Task.Delay(TimeSpan.FromSeconds(10))).ConfigureAwait(false);
                        }
                        if (job != null) job.Dispose();
                        TryKill(process);
                        if (cancellationToken.IsCancellationRequested) cancellationToken.ThrowIfCancellationRequested();
                        return Failure("启动等待超时，已结束本次启动。请检查磁盘和安全软件后重试。");
                    }

                    // A descendant must not keep inherited pipe handles open
                    // indefinitely after the controller has exited.
                    var outputTask = Task.WhenAll(stdoutTask, stderrTask);
                    if (await Task.WhenAny(outputTask, Task.Delay(TimeSpan.FromSeconds(2), cancellationToken)).ConfigureAwait(false) != outputTask)
                    {
                        cancellationToken.ThrowIfCancellationRequested();
                        return Failure("启动控制器已退出，但结果读取未完成。已结束本次启动，请重试。");
                    }
                    await outputTask.ConfigureAwait(false);
                    var stdout = stdoutTask.Result.Trim();
                    var stderr = stderrTask.Result.Trim();
                    if (stdout.Length == 0) return Failure(stderr.Length == 0 ? "控制器没有返回结果。" : stderr);

                    CoreResponse response;
                    try
                    {
                        response = serializer.Deserialize<CoreResponse>(stdout);
                    }
                    catch (Exception exception)
                    {
                        return Failure("控制器返回格式错误：" + exception.Message + Environment.NewLine + stdout);
                    }
                    var error = response != null && !response.ok
                        ? response.message
                        : (stderr.Length == 0 ? null : stderr);
                    if (exitTask.Result != 0 && response != null && response.ok) return Failure("启动控制器异常退出，请重试。");
                    if (response != null && response.ok && job != null) job.ReleaseProcesses();
                    return new CoreCallResult { Response = response, Error = error };
                }
            }
            catch (OperationCanceledException)
            {
                throw;
            }
            catch (Exception exception)
            {
                return Failure(exception.Message);
            }
            finally
            {
                if (job != null) job.Dispose();
                if (markerDirectory != null)
                {
                    try { File.Delete(Path.Combine(markerDirectory, "cancel")); File.Delete(Path.Combine(markerDirectory, "ready")); Directory.Delete(markerDirectory); }
                    catch (IOException) { }
                    catch (UnauthorizedAccessException) { }
                }
            }
        }

        private async Task<string> ReadErrorAsync(StreamReader reader, IProgress<StartupProgress> progress)
        {
            var errors = new StringBuilder();
            string line;
            const string prefix = "QQT_STARTUP_PROGRESS ";
            while ((line = await reader.ReadLineAsync().ConfigureAwait(false)) != null)
            {
                if (line.StartsWith(prefix, StringComparison.Ordinal))
                {
                    try { var update = new JavaScriptSerializer().Deserialize<StartupProgress>(line.Substring(prefix.Length)); if (update != null && progress != null) progress.Report(update); }
                    catch (ArgumentException) { errors.AppendLine("无法读取启动进度。"); }
                }
                else errors.AppendLine(line);
            }
            return errors.ToString();
        }

        private static CoreCallResult Failure(string message)
        {
            return new CoreCallResult { Error = message };
        }

        private static void TryKill(Process process)
        {
            try
            {
                if (process != null && !process.HasExited) process.Kill();
            }
            catch
            {
                // A racing process exit is harmless. The next status refresh reconciles state.
            }
        }

        // Implements the CommandLineToArgvW escaping rules. Every argument is
        // quoted so spaces, trailing slashes and embedded quotes round-trip.
        private static string QuoteWindowsArgument(string value)
        {
            if (value == null) return "\"\"";
            var builder = new StringBuilder(value.Length + 2);
            builder.Append('"');
            var backslashes = 0;
            foreach (var character in value)
            {
                if (character == '\\')
                {
                    backslashes++;
                    continue;
                }
                if (character == '"')
                {
                    builder.Append('\\', backslashes * 2 + 1);
                    builder.Append('"');
                    backslashes = 0;
                    continue;
                }
                builder.Append('\\', backslashes);
                backslashes = 0;
                builder.Append(character);
            }
            builder.Append('\\', backslashes * 2);
            builder.Append('"');
            return builder.ToString();
        }
    }
}

namespace QQTang.Launcher.Wpf
{
    internal sealed class StartupProgress
    {
        public string stage { get; set; }
        public string message { get; set; }
        public int @checked { get; set; }
        public int total { get; set; }
        public bool discovering { get; set; }
    }

    // This job only owns the controller created by this call and its children.
    // The controller waits for a readiness file until assignment is complete.
    internal sealed class StartupProcessJob : IDisposable
    {
        [StructLayout(LayoutKind.Sequential)] private struct BasicLimits
        {
            public long ProcessTime, JobTime;
            public uint Flags;
            public UIntPtr MinimumWorkingSet, MaximumWorkingSet;
            public uint ActiveProcesses;
            public UIntPtr Affinity;
            public uint Priority, Scheduling;
        }
        [StructLayout(LayoutKind.Sequential)] private struct ExtendedLimits
        {
            public BasicLimits Basic;
            public ulong ReadOperations, WriteOperations, OtherOperations, ReadBytes, WriteBytes, OtherBytes;
            public UIntPtr ProcessMemory, JobMemory, PeakProcessMemory, PeakJobMemory;
        }
        [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)] private static extern IntPtr CreateJobObject(IntPtr attributes, string name);
        [DllImport("kernel32.dll", SetLastError=true)] private static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
        [DllImport("kernel32.dll", SetLastError=true)] private static extern bool SetInformationJobObject(IntPtr job, int infoClass, ref ExtendedLimits limits, int size);
        [DllImport("kernel32.dll")] private static extern bool CloseHandle(IntPtr handle);
        private IntPtr handle;
        public StartupProcessJob()
        {
            handle = CreateJobObject(IntPtr.Zero, null);
            if (handle == IntPtr.Zero) throw new Win32Exception(Marshal.GetLastWin32Error());
            try { SetKillOnClose(true); } catch { Dispose(); throw; }
        }
        private void SetKillOnClose(bool enabled)
        {
            var limits = new ExtendedLimits();
            limits.Basic.Flags = enabled ? 0x2000u : 0u;
            if (!SetInformationJobObject(handle, 9, ref limits, Marshal.SizeOf(typeof(ExtendedLimits)))) throw new Win32Exception(Marshal.GetLastWin32Error());
        }
        public void Assign(Process process) { if (!AssignProcessToJobObject(handle, process.Handle)) throw new Win32Exception(Marshal.GetLastWin32Error()); }
        public void ReleaseProcesses() { SetKillOnClose(false); }
        public void Dispose() { if (handle != IntPtr.Zero) { CloseHandle(handle); handle = IntPtr.Zero; } }
    }
}
