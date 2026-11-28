using QQTang.Launcher.Wpf;
using System;
using System.ComponentModel;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Threading;

namespace QQTang.ServerLauncher
{
    public partial class MainWindow : Window
    {
        private static readonly Brush RunningBrush = new SolidColorBrush(Color.FromRgb(42, 157, 100));
        private static readonly Brush StoppedBrush = new SolidColorBrush(Color.FromRgb(118, 134, 145));
        private readonly LauncherCoreClient core;
        private readonly DispatcherTimer statusTimer;
        private readonly CancellationTokenSource lifetime = new CancellationTokenSource();
        private bool busy;
        private bool statusPending;
        private bool applyingSettings;
        private bool closingAfterStop;
        private string gmUrl = "http://127.0.0.1:18100/gm/";

        public MainWindow()
        {
            InitializeComponent();
            core = new LauncherCoreClient(AppDomain.CurrentDomain.BaseDirectory);
            LogPathText.Text = "诊断日志：" + core.DiagnosticPath;
            ModeCombo.SelectedIndex = 0;
            PopulateIPCandidates(null);
            UpdateModeControls();
            statusTimer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(1500) };
            statusTimer.Tick += async delegate { await RefreshStatusAsync(false); };
            Loaded += MainWindow_Loaded;
            Closing += MainWindow_Closing;
            Closed += MainWindow_Closed;
        }

        private async void MainWindow_Loaded(object sender, RoutedEventArgs e)
        {
            if (!core.IsAvailable)
            {
                ShowFailure("启动器组件缺失：" + core.CorePath);
                return;
            }
            await RefreshStatusAsync(true);
            statusTimer.Start();
        }

        private async void MainWindow_Closing(object sender, CancelEventArgs e)
        {
            if (closingAfterStop || !core.IsAvailable) return;
            if (busy)
            {
                e.Cancel = true;
                StatusText.Text = "当前操作尚未完成，请稍候再关闭。";
                return;
            }

            e.Cancel = true;
            closingAfterStop = true;
            statusTimer.Stop();
            SetBusy(true);
            StatusText.Text = "正在停止服务端……";
            try
            {
                var result = await core.CallAsync(
                    new[] { "-action", "stop-server" }, null,
                    TimeSpan.FromSeconds(25), CancellationToken.None);
                if (!result.Succeeded)
                {
                    closingAfterStop = false;
                    SetBusy(false);
                    ShowFailure(result.Error ?? "停止服务端失败。窗口未关闭。");
                    return;
                }
                lifetime.Cancel();
                Close();
            }
            catch (Exception exception)
            {
                closingAfterStop = false;
                SetBusy(false);
                ShowFailure("停止服务端失败：" + exception.Message);
            }
        }

        private void MainWindow_Closed(object sender, EventArgs e)
        {
            statusTimer.Stop();
            lifetime.Cancel();
            lifetime.Dispose();
        }

        private void ModeCombo_SelectionChanged(object sender, SelectionChangedEventArgs e)
        {
            if (!applyingSettings) UpdateModeControls();
        }

        private void ServerAddressCombo_KeyUp(object sender, KeyEventArgs e)
        {
            UpdateAddressText();
        }

        private void ServerAddressCombo_LostFocus(object sender, RoutedEventArgs e)
        {
            UpdateAddressText();
        }

        private void RemoteGMCheck_Changed(object sender, RoutedEventArgs e)
        {
            UpdateRemoteGMControls();
        }

        private async void StartServer_Click(object sender, RoutedEventArgs e)
        {
            var publish = AddressText();
            var mode = ModeValue();
            var isDNS = Uri.CheckHostName(publish) == UriHostNameType.Dns;
            if (!NetworkAddressService.IsValidIPv4(publish) && !(mode == "remote-host" && isDNS))
            {
                ShowFailure(mode == "remote-host"
                    ? "公网公布地址必须是有效的 IPv4 地址或域名。"
                    : "公布地址必须是有效的 IPv4 地址。");
                return;
            }
            var contentURL = (ActivityContentURLText.Text ?? String.Empty).Trim();
            Uri contentAddress;
            if (contentURL.Length != 0 && (!Uri.TryCreate(contentURL, UriKind.Absolute, out contentAddress) ||
                (contentAddress.Scheme != "http" && contentAddress.Scheme != "https") || contentAddress.UserInfo.Length != 0 ||
                contentAddress.Query.Length != 0 || contentAddress.Fragment.Length != 0))
            {
                ShowFailure("活动资源地址必须是完整的 HTTP 或 HTTPS 地址，不能包含账号、查询参数或片段。");
                return;
            }
            var arguments = new List<string>
            {
                "-action", "start-server", "-mode", mode,
                "-server-ip", publish, "-client-ip", publish,
                "-activity-content-url", contentURL
            };
            if (RemoteGMCheck.IsChecked == true) arguments.Add("-gm-remote");
            await RunOperationAsync("启动 堂屿旧梦服务端", arguments.ToArray(), null, TimeSpan.FromSeconds(65));
        }

        private async void StopServer_Click(object sender, RoutedEventArgs e)
        {
            await RunOperationAsync("停止 堂屿旧梦服务端", new[] { "-action", "stop-server" }, null, TimeSpan.FromSeconds(25));
        }

        private void CopyAddress_Click(object sender, RoutedEventArgs e)
        {
            var address = AddressText();
            if (address.Length == 0) return;
            try
            {
                Clipboard.SetText(address);
                StatusText.Text = "服务器地址已复制：" + address;
            }
            catch (Exception exception)
            {
                ShowFailure("复制服务器地址失败：" + exception.Message);
            }
        }

        private async void SaveGM_Click(object sender, RoutedEventArgs e)
        {
            var username = GMUserText.Text.Trim();
            var password = GMPasswordBox.Password;
            if (username.Length == 0)
            {
                ShowFailure("远程 GM 用户名不能为空。");
                return;
            }
            if (password.Length == 0)
            {
                ShowFailure("远程 GM 密码不能为空。");
                return;
            }
            var succeeded = await RunOperationAsync(
                "保存远程 GM 密码",
                new[] { "-action", "save-gm", "-username", username, "-password-stdin" },
                password + Environment.NewLine,
                TimeSpan.FromSeconds(25));
            if (succeeded) GMPasswordBox.Clear();
        }

        private void OpenGM_Click(object sender, RoutedEventArgs e)
        {
            OpenExternal(gmUrl, "打开 GM 失败");
        }

        private void SourceLink_Click(object sender, RoutedEventArgs e)
        {
            OpenExternal("https://github.com/qqtang-dev-team/qqtang-dev", "打开项目主页失败");
        }

        private async Task<bool> RunOperationAsync(string title, string[] arguments, string standardInput, TimeSpan timeout)
        {
            if (busy) return false;
            SetBusy(true);
            StatusText.Text = title + Environment.NewLine + "请稍候……";
            var succeeded = false;
            try
            {
                var result = await core.CallAsync(arguments, standardInput, timeout, lifetime.Token);
                if (result.Response != null) ApplyResponse(result.Response, true);
                succeeded = result.Succeeded;
                if (!succeeded) ShowFailure(result.Error ?? "启动器组件没有返回结果。");
            }
            catch (OperationCanceledException)
            {
                return false;
            }
            finally
            {
                SetBusy(false);
            }
            await RefreshStatusAsync(false);
            return succeeded;
        }

        private async Task RefreshStatusAsync(bool initialize)
        {
            if (busy || statusPending || !core.IsAvailable || lifetime.IsCancellationRequested) return;
            statusPending = true;
            try
            {
                var result = await core.CallAsync(
                    new[] { "-action", "status" }, null, TimeSpan.FromSeconds(8), lifetime.Token);
                if (result.Succeeded)
                {
                    ApplyResponse(result.Response, false);
                    if (initialize && result.Response.status != null) ApplySettings(result.Response.status.settings);
                }
                else if (initialize)
                {
                    ShowFailure(result.Error ?? "无法读取启动器状态。");
                }
            }
            catch (OperationCanceledException)
            {
                // The window is closing.
            }
            finally
            {
                statusPending = false;
            }
        }

        private void ApplySettings(NetworkSettings settings)
        {
            if (settings == null) return;
            applyingSettings = true;
            try
            {
                ModeCombo.SelectedIndex = settings.mode == "lan-host" ? 1 : settings.mode == "remote-host" ? 2 : 0;
                ServerAddressCombo.Text = settings.server_ip ?? "127.0.0.1";
                ActivityContentURLText.Text = settings.activity_content_url ?? String.Empty;
                RemoteGMCheck.IsChecked = settings.gm_remote && ModeCombo.SelectedIndex != 0;
            }
            finally
            {
                applyingSettings = false;
            }
            UpdateModeControls();
        }

        private void ApplyResponse(CoreResponse response, bool showMessage)
        {
            if (response == null || response.status == null) return;
            var status = response.status;
            PopulateIPCandidates(response.ip_candidates);
            ServerStateText.Text = status.server_running ? "● 正在运行" : "● 未运行";
            ServerStateText.Foreground = status.server_running ? RunningBrush : StoppedBrush;
            gmUrl = String.IsNullOrWhiteSpace(status.gm_url) ? "http://127.0.0.1:18100/gm/" : status.gm_url;
            GMAddressText.Text = gmUrl.IndexOf("127.0.0.1", StringComparison.OrdinalIgnoreCase) >= 0
                ? "本机地址：" + gmUrl + "（本机访问无需密码）"
                : "GM 地址：" + gmUrl;

            var lines = new List<string>();
            if (showMessage && !String.IsNullOrWhiteSpace(response.message)) lines.Add(response.message);
            lines.Add(status.server_running ? "服务端：正在运行（PID " + status.server_pid + "）" : "服务端：未运行");
            if (status.settings != null)
            {
                var bind = status.settings.mode == "local" ? "127.0.0.1" : "0.0.0.0";
                lines.Add("监听地址：" + bind + "；客户端填写：" + status.settings.server_ip);
                lines.Add("远程 GM：" + (status.settings.gm_remote ? "已启用" : "未启用"));
            }
            StatusText.Text = String.Join(Environment.NewLine, lines);
        }

        private void PopulateIPCandidates(IEnumerable<string> values)
        {
            var current = AddressText();
            var candidates = NetworkAddressService.PrivateIPv4Candidates(values).ToArray();
            ServerAddressCombo.Items.Clear();
            foreach (var candidate in candidates) ServerAddressCombo.Items.Add(candidate);
            if (current.Length != 0) ServerAddressCombo.Text = current;
        }

        private void UpdateModeControls()
        {
            var index = ModeCombo.SelectedIndex < 0 ? 0 : ModeCombo.SelectedIndex;
            if (index == 0)
            {
                ServerAddressCombo.Text = "127.0.0.1";
                ServerAddressCombo.IsEnabled = false;
                ModeHelpText.Text = "只允许本机连接，监听 127.0.0.1。";
                RemoteGMCheck.IsChecked = false;
                RemoteGMCheck.IsEnabled = false;
            }
            else if (index == 1)
            {
                ServerAddressCombo.IsEnabled = true;
                if (!NetworkAddressService.IsPrivateText(AddressText()) && ServerAddressCombo.Items.Count > 0)
                    ServerAddressCombo.Text = ServerAddressCombo.Items[0].ToString();
                ModeHelpText.Text = "监听所有网卡。请选择其他玩家可访问的局域网 IP。";
                RemoteGMCheck.IsEnabled = true;
            }
            else
            {
                ServerAddressCombo.IsEnabled = true;
                if (NetworkAddressService.IsPrivateText(AddressText()) || AddressText() == "127.0.0.1")
                    ServerAddressCombo.Text = String.Empty;
                ModeHelpText.Text = "监听所有网卡。填写公网 IP 或域名，并自行开放端口。";
                RemoteGMCheck.IsEnabled = true;
            }
            UpdateAddressText();
            UpdateRemoteGMControls();
        }

        private void UpdateRemoteGMControls()
        {
            var enabled = RemoteGMCheck.IsEnabled && RemoteGMCheck.IsChecked == true && !busy;
            GMUserText.IsEnabled = enabled;
            GMPasswordBox.IsEnabled = enabled;
            SaveGMButton.IsEnabled = enabled;
        }

        private void UpdateAddressText()
        {
            var address = AddressText();
            ClientAddressText.Text = "客户端使用：" + (address.Length == 0 ? "尚未填写" : address);
        }

        private string ModeValue()
        {
            return ModeCombo.SelectedIndex == 1 ? "lan-host" : ModeCombo.SelectedIndex == 2 ? "remote-host" : "local";
        }

        private string AddressText()
        {
            return (ServerAddressCombo.Text ?? String.Empty).Trim();
        }

        private void SetBusy(bool value)
        {
            busy = value;
            ServerPanel.IsEnabled = !value;
            GMPanel.IsEnabled = !value;
            BusyText.Visibility = value ? Visibility.Visible : Visibility.Collapsed;
            if (!value) UpdateRemoteGMControls();
        }

        private void ShowFailure(string message)
        {
            StatusText.Text = "失败：" + message + Environment.NewLine + "诊断日志：" + core.DiagnosticPath;
            MessageBox.Show(this, message + Environment.NewLine + Environment.NewLine + "诊断日志：" + core.DiagnosticPath,
                "堂屿旧梦服务端", MessageBoxButton.OK, MessageBoxImage.Error);
        }

        private void OpenExternal(string target, string failureTitle)
        {
            try
            {
                Process.Start(new ProcessStartInfo(target) { UseShellExecute = true });
            }
            catch (Exception exception)
            {
                ShowFailure(failureTitle + "：" + exception.Message);
            }
        }
    }
}
