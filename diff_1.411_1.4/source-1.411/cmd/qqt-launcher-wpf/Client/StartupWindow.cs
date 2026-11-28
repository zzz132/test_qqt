using System;
using System.Diagnostics;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Threading;
using QQTang.Launcher.Wpf;

namespace QQTang.ClientLauncher
{
    internal sealed class StartupWindow : Window
    {
        private readonly LauncherCoreClient core;
        private readonly TextBlock stage = new TextBlock { TextWrapping = TextWrapping.Wrap, FontSize = 16 };
        private readonly TextBlock detail = new TextBlock { TextWrapping = TextWrapping.Wrap, Margin = new Thickness(0, 10, 0, 10) };
        private readonly TextBlock elapsed = new TextBlock { Margin = new Thickness(0, 10, 0, 10) };
        private readonly ProgressBar bar = new ProgressBar { Height = 18, IsIndeterminate = true };
        private readonly Button retry = new Button { Content = "重新检查并启动", MinWidth = 120, Visibility = Visibility.Collapsed };
        private readonly Button cancel = new Button { Content = "取消", MinWidth = 80, Margin = new Thickness(10, 0, 0, 0) };
        private readonly TaskCompletionSource<bool> completion = new TaskCompletionSource<bool>();
        private readonly Stopwatch watch = new Stopwatch();
        private readonly DispatcherTimer timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        private CancellationTokenSource attempt;
        private bool busy;
        public StartupWindow(LauncherCoreClient core)
        {
            this.core = core;
            Title = "堂屿旧梦 · 正在启动";
            Width = 500; SizeToContent = SizeToContent.Height; ResizeMode = ResizeMode.NoResize;
            MaxHeight = Math.Max(300, SystemParameters.WorkArea.Height - 80);
            WindowStartupLocation = WindowStartupLocation.CenterScreen;
            var panel = new StackPanel { Margin = new Thickness(24) };
            panel.Children.Add(stage); panel.Children.Add(detail); panel.Children.Add(bar); panel.Children.Add(elapsed);
            var buttons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right };
            buttons.Children.Add(retry); buttons.Children.Add(cancel); panel.Children.Add(buttons);
            Content = new ScrollViewer { Content = panel, VerticalScrollBarVisibility = ScrollBarVisibility.Auto };
            retry.Click += async (s, e) => await StartAttempt();
            cancel.Click += (s, e) => { if (busy) CancelAttempt(); else Close(); };
            timer.Tick += (s, e) => elapsed.Text = "已等待 " + (int)watch.Elapsed.TotalSeconds + " 秒";
            Closing += (s, e) => { if (busy) { e.Cancel = true; CancelAttempt(); } };
            Closed += (s, e) => { timer.Stop(); completion.TrySetResult(true); };
            Loaded += async (s, e) => await StartAttempt();
        }
        public Task RunAsync() { Show(); return completion.Task; }
        private void CancelAttempt()
        {
            cancel.IsEnabled = false;
            stage.Text = "正在取消本次启动…";
            attempt.Cancel();
        }
        private async Task StartAttempt()
        {
            if (busy) return;
            busy = true; attempt = new CancellationTokenSource();
            retry.Visibility = Visibility.Collapsed; cancel.Content = "取消"; cancel.IsEnabled = true;
            stage.Text = "正在准备启动"; detail.Text = "首次启动或磁盘繁忙时，文件检查可能需要更长时间。";
            bar.IsIndeterminate = true; watch.Restart(); timer.Start();
            try
            {
                var result = await core.CallAsync(new[] { "-action", "start-client", "-native-login" }, null,
                    TimeSpan.FromMinutes(10), attempt.Token, new Progress<StartupProgress>(p =>
                    {
                        if (attempt.IsCancellationRequested || !busy) return;
                        stage.Text = p.message;
                        bool count = p.stage == "inspection";
                        bar.IsIndeterminate = !count || p.discovering || p.total <= 0;
                        if (!bar.IsIndeterminate) { bar.Maximum = p.total; bar.Value = p.@checked; }
                        detail.Text = count ? (p.discovering ? "正在枚举文件，已检查 " + p.@checked + " 个" : "已检查 " + p.@checked + " / " + p.total + " 个文件") : "正在等待启动组件就绪，请稍候。";
                    }));
                if (result.Succeeded) { busy = false; Close(); return; }
                stage.Text = "本次启动未完成";
                detail.Text = (result.Error ?? "客户端未能启动。") + "\n可重新检查并启动；诊断日志：" + core.DiagnosticPath;
            }
            catch (OperationCanceledException) { stage.Text = "已取消本次启动"; detail.Text = "本次启动的进程已清理，可以重试或关闭。"; }
            catch (Exception ex) { stage.Text = "本次启动未完成"; detail.Text = ex.Message; }
            finally { busy = false; timer.Stop(); watch.Stop(); attempt.Dispose(); }
            bar.IsIndeterminate = false; bar.Value = 0;
            retry.Visibility = Visibility.Visible; cancel.Content = "关闭"; cancel.IsEnabled = true;
        }
    }
}
