using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Web.Script.Serialization;

// This updater never runs the client. The only persistent changes on success
// are uiMain.pyc and its single release-manifest files[] entry.
internal static class UpdateUi
{
    const string UiRelative = "runtime/client-patched/res/uiRes/uiMain.pyc";
    static readonly Encoding Utf8 = new UTF8Encoding(false, true);
    static readonly JavaScriptSerializer Json =
        new JavaScriptSerializer { MaxJsonLength = 64 * 1024 * 1024, RecursionLimit = 128 };
    static string Root, Ui, Manifest, Transaction;
#if ROOMCOIN_TESTS
    static bool FailAfterUi;
#endif

    static int Main(string[] args)
    {
        try
        {
            if (args.Length < 3 || (args[0] != "--check" && args[0] != "--apply"))
                throw new Exception("Usage: --check|--apply CLIENT_ROOT PAYLOAD");
#if ROOMCOIN_TESTS
            FailAfterUi = args.Length == 4 && args[3] == "--test-fail-after-ui";
#else
            if (args.Length != 3)
                throw new Exception("Unexpected updater argument");
#endif
            Root = Path.GetFullPath(args[1]).TrimEnd(Path.DirectorySeparatorChar);
            if (Root.StartsWith(@"\\") || Root == Path.GetPathRoot(Root).TrimEnd(Path.DirectorySeparatorChar))
                throw new Exception("请选择本机已安装的QQ堂1.4目录。");
            Ui = Path.Combine(Root, UiRelative.Replace('/', Path.DirectorySeparatorChar));
            Manifest = Path.Combine(Root, "release-manifest.json");
            Transaction = Path.Combine(Root, ".qqt-room-coin-ui-transaction");
            SafePath(Ui);
            SafePath(Manifest);
            SafePath(Transaction);
            if (!File.Exists(Path.Combine(Root, "QQTang-Client.exe")))
                throw new Exception("所选目录不是已安装的QQ堂1.4。");
            byte[] payload = ReadBounded(args[2], 8 * 1024 * 1024);
            if (Hash(payload) != ProductPins.NewUiHash || payload.Length != ProductPins.NewUiSize)
                throw new Exception("更新包UI文件损坏。");
            using (Mutex mutex = new Mutex(false, @"Local\QQTang.RoomCoinUI." +
                                                      Hash(Utf8.GetBytes(Root.ToUpperInvariant()))))
            {
                bool held;
                try
                {
                    held = mutex.WaitOne(0);
                }
                catch (AbandonedMutexException)
                {
                    held = true;
                }
                if (!held)
                    throw new Exception("该目录已有更新正在进行。");
                try
                {
                    CheckIdle();
                    if (Directory.Exists(Transaction))
                    {
                        if (File.Exists(Path.Combine(Transaction, "journal.json")))
                        {
                            ValidateJournal();
                            if (args[0] == "--check")
                            {
                                Report("READY_RECOVERY");
                                return 0;
                            }
                            Recover();
                        }
                        else
                        {
                            ValidatePreparation(payload);
                            if (args[0] == "--check")
                            {
                                Report("READY_PREPARATION");
                                return 0;
                            }
                            CleanTransaction();
                        }
                    }
                    byte[] beforeUi = ReadBounded(Ui, 8 * 1024 * 1024),
                           beforeManifest = ReadBounded(Manifest, 64 * 1024 * 1024);
                    string beforeHash = Hash(beforeUi);
                    byte[] afterManifest = PatchManifest(beforeManifest, beforeHash, beforeUi.Length);
                    if (beforeHash == ProductPins.NewUiHash)
                    {
                        Report("ALREADY_INSTALLED");
                        return 0;
                    }
                    if (args[0] == "--check")
                    {
                        Report("READY");
                        return 0;
                    }
                    Install(beforeUi, beforeManifest, payload, afterManifest);
                    Report("INSTALLED");
                    return 0;
                }
                finally
                {
                    mutex.ReleaseMutex();
                }
            }
        }
        catch (Exception error)
        {
            Report(error.Message);
            return 1;
        }
    }

    static void Report(string message)
    {
        if (message.Length > 2048)
            message = message.Substring(0, 2048);
        Console.WriteLine(message);
        try
        {
            File.WriteAllText(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "ui-update-result.txt"),
                              message, Utf8);
        }
        catch
        {
        }
    }

    static byte[] ReadBounded(string path, int maximum)
    {
        FileInfo info = new FileInfo(path);
        if (!info.Exists || info.Length <= 0 || info.Length > maximum ||
            (info.Attributes & FileAttributes.ReparsePoint) != 0)
            throw new Exception("更新所需文件缺失、过大或为链接。");
        return File.ReadAllBytes(path);
    }
    static string Hash(byte[] data)
    {
        using (SHA256 h = SHA256.Create()) return BitConverter.ToString(h.ComputeHash(data))
            .Replace("-", "")
            .ToLowerInvariant();
    }
    static string FileHash(string path)
    {
        return Hash(ReadBounded(path, 64 * 1024 * 1024));
    }
    static void SafePath(string path)
    {
        string full = Path.GetFullPath(path);
        if (!full.StartsWith(Root + Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase))
            throw new Exception("更新路径越界。");
        for (string p = full; p != null; p = Path.GetDirectoryName(p))
        {
            if ((File.Exists(p) || Directory.Exists(p)) &&
                (File.GetAttributes(p) & FileAttributes.ReparsePoint) != 0)
                throw new Exception("更新目录不能包含链接或重解析点。");
        }
    }
    static void WriteSynced(string path, byte[] bytes)
    {
        using (FileStream f = new FileStream(path, FileMode.CreateNew, FileAccess.Write, FileShare.None))
        {
            f.Write(bytes, 0, bytes.Length);
            f.Flush(true);
        }
    }

    // Locate just the top-level files[] entry. Preserve all other manifest
    // text byte-for-byte, including its BOM, formatting and unknown fields.
    static int Space(string s, int p)
    {
        while (p < s.Length && Char.IsWhiteSpace(s[p]))
            p++;
        return p;
    }
    static int StringEnd(string s, int p)
    {
        for (int i = p + 1; i < s.Length; i++)
        {
            if (s[i] == '\\')
                i++;
            else if (s[i] == '"')
                return i + 1;
        }
        throw new Exception("Malformed JSON string");
    }
    static int ValueEnd(string s, int p)
    {
        if (s[p] == '"')
            return StringEnd(s, p);
        if (s[p] == '{' || s[p] == '[')
        {
            int depth = 0;
            for (int i = p; i < s.Length; i++)
            {
                char c = s[i];
                if (c == '"')
                    i = StringEnd(s, i) - 1;
                else if (c == '{' || c == '[')
                    depth++;
                else if (c == '}' || c == ']')
                {
                    if (--depth == 0)
                        return i + 1;
                }
            }
            throw new Exception("Malformed JSON container");
        }
        while (p < s.Length && s[p] != ',' && s[p] != '}' && s[p] != ']' && !Char.IsWhiteSpace(s[p]))
            p++;
        return p;
    }
    static byte[] PatchManifest(byte[] bytes, string uiHash, int uiSize)
    {
        if (uiHash != ProductPins.OldUiHash && uiHash != ProductPins.NewUiHash)
            throw new Exception("uiMain来源不同；未覆盖，请使用与本更新配对的1.4客户端。");
        bool bom = bytes.Length >= 3 && bytes[0] == 239 && bytes[1] == 187 && bytes[2] == 191;
        string text = Utf8.GetString(bytes, bom ? 3 : 0, bytes.Length - (bom ? 3 : 0));
        Dictionary<string, object> manifest = Json.DeserializeObject(text) as Dictionary<string, object>;
        if (manifest == null || !manifest.ContainsKey("client_build") ||
            Convert.ToInt32(manifest["client_build"], CultureInfo.InvariantCulture) != 4 ||
            !manifest.ContainsKey("product_version") ||
            Convert.ToString(manifest["product_version"], CultureInfo.InvariantCulture) != "1.4.0.0")
            throw new Exception("安装清单不是QQ堂1.4。");
        object value;
        if (!manifest.TryGetValue("files", out value))
            throw new Exception("缺少文件清单。");
        object[] entries = value as object[];
        if (entries == null)
            throw new Exception("文件清单格式异常。");
        Dictionary<string, object> target = null;
        int index = -1;
        for (int i = 0; i < entries.Length; i++)
        {
            Dictionary<string, object> entry = entries[i] as Dictionary<string, object>;
            if (entry == null || !entry.ContainsKey("path"))
                throw new Exception("文件清单条目异常。");
            if (String.Equals(Convert.ToString(entry["path"]).Replace('\\', '/'), UiRelative,
                              StringComparison.OrdinalIgnoreCase))
            {
                if (target != null)
                    throw new Exception("UI清单重复。");
                target = entry;
                index = i;
            }
        }
        if (target == null || !target.ContainsKey("sha256") || !target.ContainsKey("size") ||
            !String.Equals(Convert.ToString(target["sha256"]), uiHash, StringComparison.OrdinalIgnoreCase) ||
            Convert.ToInt64(target["size"], CultureInfo.InvariantCulture) != uiSize)
            throw new Exception("UI与安装清单不一致；未覆盖。");
        if (uiHash == ProductPins.NewUiHash)
            return bytes;
        int p = Space(text, 0) + 1, array = -1;
        while ((p = Space(text, p)) < text.Length && text[p] != '}')
        {
            int keyEnd = StringEnd(text, p);
            string key = Json.Deserialize<string>(text.Substring(p, keyEnd - p));
            p = Space(text, keyEnd);
            if (text[p++] != ':')
                throw new Exception("Malformed JSON property");
            p = Space(text, p);
            int end = ValueEnd(text, p);
            if (key == "files")
            {
                if (array != -1)
                    throw new Exception("重复files属性。");
                array = p;
            }
            p = Space(text, end);
            if (text[p] == ',')
                p++;
        }
        if (array < 0 || text[array] != '[')
            throw new Exception("Malformed files array");
        p = Space(text, array + 1);
        for (int i = 0; i < index; i++)
        {
            p = Space(text, ValueEnd(text, p));
            if (text[p++] != ',')
                throw new Exception("Malformed files entry");
            p = Space(text, p);
        }
        int stop = ValueEnd(text, p);
        target["size"] = ProductPins.NewUiSize;
        target["sha256"] = ProductPins.NewUiHash;
        string updated = text.Substring(0, p) + Json.Serialize(target) + text.Substring(stop);
        byte[] body = Utf8.GetBytes(updated);
        if (!bom)
            return body;
        byte[] output = new byte[body.Length + 3];
        output[0] = 239;
        output[1] = 187;
        output[2] = 191;
        Buffer.BlockCopy(body, 0, output, 3, body.Length);
        return output;
    }

    static Dictionary<string, object> ValidateJournal()
    {
        SafePath(Transaction);
        ValidateTransactionFiles();
        Dictionary<string, object> j = Json.DeserializeObject(Utf8.GetString(
            ReadBounded(Path.Combine(Transaction, "journal.json"), 4096))) as Dictionary<string, object>;
        if (j == null || Convert.ToString(j["root"]) != Root ||
            Convert.ToString(j["old_ui"]) != ProductPins.OldUiHash ||
            Convert.ToString(j["new_ui"]) != ProductPins.NewUiHash ||
            FileHash(Path.Combine(Transaction, "ui.old")) != ProductPins.OldUiHash ||
            FileHash(Path.Combine(Transaction, "manifest.old")) != Convert.ToString(j["old_manifest"]))
            throw new Exception("中断更新的身份不匹配，未修改文件。");
        byte[] backupUi = ReadBounded(Path.Combine(Transaction, "ui.old"), 8 * 1024 * 1024);
        byte[] backupManifest = ReadBounded(Path.Combine(Transaction, "manifest.old"), 64 * 1024 * 1024);
        if (Hash(PatchManifest(backupManifest, ProductPins.OldUiHash, backupUi.Length)) !=
            Convert.ToString(j["new_manifest"]))
            throw new Exception("中断清单不属于本次UI更新。");
        string u = FileHash(Ui), m = FileHash(Manifest);
        if ((u != ProductPins.OldUiHash && u != ProductPins.NewUiHash) ||
            (m != Convert.ToString(j["old_manifest"]) && m != Convert.ToString(j["new_manifest"])))
            throw new Exception("中断后文件被其它更新更改，未覆盖。");
        return j;
    }
    static byte[] JournalBytes(byte[] oldManifest, byte[] newManifest)
    {
        var j = new Dictionary<string, object> { { "root", Root },
                                                 { "old_ui", ProductPins.OldUiHash },
                                                 { "new_ui", ProductPins.NewUiHash },
                                                 { "old_manifest", Hash(oldManifest) },
                                                 { "new_manifest", Hash(newManifest) } };
        return Utf8.GetBytes(Json.Serialize(j));
    }
    static void ValidatePreparation(byte[] payload)
    {
        SafePath(Transaction);
        ValidateTransactionFiles();
        byte[] oldUi = ReadBounded(Ui, 8 * 1024 * 1024);
        if (Hash(oldUi) != ProductPins.OldUiHash)
            throw new Exception("未发布事务的安装目标已变化，未清理或覆盖。");
        byte[] oldManifest = ReadBounded(Manifest, 64 * 1024 * 1024);
        byte[] newManifest = PatchManifest(oldManifest, ProductPins.OldUiHash, oldUi.Length);
        var expected =
            new Dictionary<string, byte[]> { { "ui.old", oldUi },
                                             { "manifest.old", oldManifest },
                                             { "ui.new", payload },
                                             { "manifest.new", newManifest },
                                             { "journal.pending", JournalBytes(oldManifest, newManifest) } };
        foreach (string path in Directory.GetFileSystemEntries(Transaction))
        {
            byte[] whole;
            if (!expected.TryGetValue(Path.GetFileName(path), out whole))
                throw new Exception("未发布事务含不属于本次准备阶段的文件。");
            FileInfo info = new FileInfo(path);
            if (info.Length > whole.Length)
                throw new Exception("准备文件不属于本次更新。");
            byte[] partial = File.ReadAllBytes(path);
            for (int i = 0; i < partial.Length; i++)
                if (partial[i] != whole[i])
                    throw new Exception("准备文件与本次输入不一致，未删除。");
        }
    }
    static void Recover()
    {
        Dictionary<string, object> j = ValidateJournal();
        if (FileHash(Ui) == ProductPins.NewUiHash &&
            FileHash(Manifest) == Convert.ToString(j["new_manifest"]))
        {
            CleanTransaction();
            return;
        }
        Restore("ui.old", Ui);
        Restore("manifest.old", Manifest);
        CleanTransaction();
    }
    static void Restore(string backup, string destination)
    {
        SafePath(destination);
        string staged = Path.Combine(Transaction, backup + ".restore");
        if (File.Exists(staged))
            File.Delete(staged);
        WriteSynced(staged, ReadBounded(Path.Combine(Transaction, backup), 64 * 1024 * 1024));
        File.Replace(staged, destination, null);
    }
    static void CleanTransaction()
    {
        // Never recursively remove an existing directory or unknown file.
        ValidateTransactionFiles();
        foreach (string name in new[] { "ui.old", "manifest.old", "ui.new", "manifest.new", "journal.pending",
                                        "journal.json", "ui.old.restore", "manifest.old.restore" })
        {
            string path = Path.Combine(Transaction, name);
            SafePath(path);
            if (File.Exists(path))
                File.Delete(path);
        }
        Directory.Delete(Transaction, false);
    }
    static void ValidateTransactionFiles()
    {
        var allowed =
            new HashSet<string>(new[] { "ui.old", "manifest.old", "ui.new", "manifest.new", "journal.pending",
                                        "journal.json", "ui.old.restore", "manifest.old.restore" },
                                StringComparer.OrdinalIgnoreCase);
        foreach (string path in Directory.GetFileSystemEntries(Transaction))
        {
            SafePath(path);
            if (!allowed.Contains(Path.GetFileName(path)) || !File.Exists(path))
                throw new Exception("更新事务目录包含未知文件，未覆盖或删除。");
        }
    }
    static void Install(byte[] oldUi, byte[] oldManifest, byte[] payload, byte[] newManifest)
    {
        Directory.CreateDirectory(Transaction);
        bool journal = false;
        try
        {
            WriteSynced(Path.Combine(Transaction, "ui.old"), oldUi);
            WriteSynced(Path.Combine(Transaction, "manifest.old"), oldManifest);
            WriteSynced(Path.Combine(Transaction, "ui.new"), payload);
            WriteSynced(Path.Combine(Transaction, "manifest.new"), newManifest);
            WriteSynced(Path.Combine(Transaction, "journal.pending"), JournalBytes(oldManifest, newManifest));
            File.Move(Path.Combine(Transaction, "journal.pending"),
                      Path.Combine(Transaction, "journal.json"));
            journal = true;
            CheckIdle();
            if (FileHash(Ui) != Hash(oldUi) || FileHash(Manifest) != Hash(oldManifest))
                throw new Exception("安装期间文件被其它窗口更新，未覆盖。");
            File.Replace(Path.Combine(Transaction, "ui.new"), Ui, null);
#if ROOMCOIN_TESTS
            if (FailAfterUi)
                throw new Exception("synthetic failure after UI replace");
#endif
            CheckIdle();
            if (FileHash(Manifest) != Hash(oldManifest))
                throw new Exception("安装清单被其它更新修改。");
            File.Replace(Path.Combine(Transaction, "manifest.new"), Manifest, null);
            if (FileHash(Ui) != ProductPins.NewUiHash || FileHash(Manifest) != Hash(newManifest))
                throw new Exception("安装后校验失败。");
            CleanTransaction();
        }
        catch
        {
            if (journal)
            {
                try
                {
                    Recover();
                }
                catch (Exception recovery)
                {
                    throw new Exception("更新未完成；保留原文件备份供再次运行恢复。" + recovery.Message);
                }
            }
            else if (Directory.Exists(Transaction))
                CleanTransaction();
            throw;
        }
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern IntPtr OpenProcess(uint access, bool inherit, int pid);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern bool QueryFullProcessImageName(IntPtr process, uint flags, StringBuilder name,
                                                 ref uint size);
    [DllImport("kernel32.dll")]
    static extern bool CloseHandle(IntPtr handle);
    static void CheckIdle()
    {
        foreach (string name in new[] { "Client", "QQTang-Client", "QQTang-Start", "qqt-launcher-core",
                                        "qqt-login-immediate", "qqt-launch-local" })
        {
            foreach (Process process in Process.GetProcessesByName(name))
                using (process)
                {
                    IntPtr handle = OpenProcess(0x1000, false, process.Id);
                    if (handle == IntPtr.Zero)
                    {
                        try
                        {
                            if (process.HasExited)
                                continue;
                        }
                        catch
                        {
                        }
                        throw new Exception("无法核实QQ堂进程状态，请自行关闭QQ堂后重试。");
                    }
                    try
                    {
                        uint size = 32768;
                        StringBuilder path = new StringBuilder((int)size);
                        if (!QueryFullProcessImageName(handle, 0, path, ref size))
                            throw new Exception("无法核实QQ堂进程状态。");
                        if (path.ToString().StartsWith(Root + Path.DirectorySeparatorChar,
                                                       StringComparison.OrdinalIgnoreCase))
                            throw new Exception(
                                "QQ堂或启动器仍在运行，请自行关闭后重试；更新器不会关闭进程。");
                    }
                    finally
                    {
                        CloseHandle(handle);
                    }
                }
        }
    }
}
