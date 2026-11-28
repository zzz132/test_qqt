using QQTang.Launcher.Wpf;
using System;
using System.Globalization;
using System.IO;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;

namespace QQTang.ClientLauncher
{
    public partial class MainWindow : Window
    {
        private readonly LauncherCoreClient core;
        private readonly CancellationTokenSource lifetime = new CancellationTokenSource();
        private bool busy;
        private bool windowClosed;

        public MainWindow()
        {
            InitializeComponent();
            VersionText.Text = "版本 " + "1.411" + " · 一个区服 · 登录后直达大厅";
            core = new LauncherCoreClient(AppDomain.CurrentDomain.BaseDirectory);
            LoadSavedFrameRate();
            Loaded += MainWindow_Loaded;
            Closed += MainWindow_Closed;
        }

        private void MainWindow_Loaded(object sender, RoutedEventArgs e)
        {
            if (!core.IsAvailable)
            {
                ShowFailure("启动器组件缺失：" + core.CorePath);
                return;
            }
            StatusText.Text = "输入账号密码，登录后直接进入游戏大厅。";
            AccountText.Focus();
        }

        private void MainWindow_Closed(object sender, EventArgs e)
        {
            windowClosed = true;
            lifetime.Cancel();
            lifetime.Dispose();
        }

        private void RootGrid_MouseLeftButtonDown(object sender, MouseButtonEventArgs e)
        {
            if (e.ButtonState != MouseButtonState.Pressed || IsInteractiveSource(e.OriginalSource as DependencyObject)) return;
            try { DragMove(); } catch (InvalidOperationException) { }
        }

        private static bool IsInteractiveSource(DependencyObject source)
        {
            for (var current = source; current != null; current = VisualTreeHelper.GetParent(current))
            {
                if (current is ButtonBase || current is TextBoxBase || current is PasswordBox) return true;
            }
            return false;
        }

        private void MinimizeButton_Click(object sender, RoutedEventArgs e)
        {
            WindowState = WindowState.Minimized;
        }

        private void CloseButton_Click(object sender, RoutedEventArgs e)
        {
            Close();
        }

        private async void LoginButton_Click(object sender, RoutedEventArgs e)
        {
            uint uin;
            var account = AccountText.Text.Trim();
            var password = PasswordInput.Password;
            if (!UInt32.TryParse(account, NumberStyles.None, CultureInfo.InvariantCulture, out uin) || uin < 10001)
            {
                ShowInputFailure("账号必须是 10001 至 4294967295 的整数。");
                AccountText.Focus();
                return;
            }
            if (!ValidPassword(password))
            {
                ShowInputFailure("密码必须为 6–16 位可打印英文字符或数字，不能包含空格。");
                PasswordInput.Focus();
                return;
            }
            var started = await RunOperationAsync(
                "正在验证账号并进入游戏大厅……",
                new[]
                {
                    "-action", "start-client",
                    "-max-fps", SelectedFrameRate().ToString(),
                    "-show-fps=" + (ShowFPSCheck.IsChecked == true).ToString().ToLowerInvariant(),
                    "-login-uin", uin.ToString(CultureInfo.InvariantCulture),
                    "-password-stdin"
                },
                password + Environment.NewLine,
                TimeSpan.FromMinutes(10));
            PasswordInput.Clear();
            if (started)
            {
                await WaitBeforeExitAsync();
                if (!windowClosed) Close();
            }
        }

        private async Task WaitBeforeExitAsync()
        {
            SetBusy(true);
            try
            {
                for (var seconds = 2; seconds > 0; seconds--)
                {
                    var message = "已进入游戏大厅，启动器将在 " + seconds + " 秒后退出……";
                    StatusText.Text = message;
                    BusyText.Text = "已进入游戏大厅，即将退出（" + seconds + "）";
                    await Task.Delay(TimeSpan.FromSeconds(1), lifetime.Token);
                }
            }
            catch (OperationCanceledException)
            {
                // The window was closed manually during the countdown.
            }
            catch (ObjectDisposedException)
            {
                // The window was closed while the countdown was waiting.
            }
        }

        private void RegisterButton_Click(object sender, RoutedEventArgs e)
        {
            if (busy) return;
            var dialog = new RegistrationWindow(core) { Owner = this };
            dialog.ShowDialog();
        }

        private void LoadSavedFrameRate()
        {
            var selected = 128;
            try
            {
                var inOptions = false;
                foreach (var raw in File.ReadAllLines(Path.Combine(core.Root, "runtime", "client-patched", "config", "GameCFG.ini")))
                {
                    var line = raw.Trim();
                    if (line.StartsWith("[") && line.EndsWith("]"))
                    {
                        inOptions = String.Equals(line, "[options]", StringComparison.OrdinalIgnoreCase);
                        continue;
                    }
                    var separator = line.IndexOf('=');
                    if (!inOptions || separator < 0 || !String.Equals(line.Substring(0, separator).Trim(), "limitfps", StringComparison.OrdinalIgnoreCase)) continue;
                    var valueText = line.Substring(separator + 1);
                    var comment = valueText.IndexOfAny(new[] { ';', '#' });
                    if (comment >= 0) valueText = valueText.Substring(0, comment);
                    int value;
                    if (Int32.TryParse(valueText.Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out value)
                        && (value == 64 || value == 128 || value == 256 || value == 512)) selected = value;
                }
            }
            catch (IOException) { }
            catch (UnauthorizedAccessException) { }
            FPS64.IsChecked = selected == 64;
            FPS128.IsChecked = selected == 128;
            FPS256.IsChecked = selected == 256;
            FPS512.IsChecked = selected == 512;
        }
        private int SelectedFrameRate()
        {
            if (FPS64.IsChecked == true) return 64;
            if (FPS128.IsChecked == true) return 128;
            if (FPS256.IsChecked == true) return 256;
            if (FPS512.IsChecked == true) return 512;
            return 128;
        }

        private static bool ValidPassword(string password)
        {
            if (String.IsNullOrEmpty(password) || password.Length < 6 || password.Length > 16) return false;
            foreach (var character in password)
                if (character < '!' || character > '~') return false;
            return true;
        }

        private void ShowInputFailure(string message)
        {
            StatusText.Text = message;
            System.Media.SystemSounds.Exclamation.Play();
        }

        private async Task<bool> RunOperationAsync(string message, string[] arguments, string standardInput, TimeSpan timeout)
        {
            if (busy) return false;
            SetBusy(true);
            StatusText.Text = message;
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
            return succeeded;
        }

        private void ApplyResponse(CoreResponse response, bool showMessage)
        {
            if (showMessage && response != null && !String.IsNullOrWhiteSpace(response.message))
                StatusText.Text = response.message;
        }

        private void SetBusy(bool value)
        {
            busy = value;
            LoginButton.IsEnabled = !value;
            RegisterButton.IsEnabled = !value;
            AccountText.IsEnabled = !value;
            PasswordInput.IsEnabled = !value;
            ShowFPSCheck.IsEnabled = !value;
            FPS64.IsEnabled = FPS128.IsEnabled = FPS256.IsEnabled = FPS512.IsEnabled = !value;
            if (!value) BusyText.Text = "正在处理，请稍候……";
            BusyOverlay.Visibility = value ? Visibility.Visible : Visibility.Collapsed;
        }

        private void ShowFailure(string message)
        {
            StatusText.Text = "失败：" + message;
            MessageBox.Show(this, message + Environment.NewLine + Environment.NewLine + "诊断日志：" + core.DiagnosticPath,
                "堂屿旧梦客户端", MessageBoxButton.OK, MessageBoxImage.Error);
        }
    }
}
