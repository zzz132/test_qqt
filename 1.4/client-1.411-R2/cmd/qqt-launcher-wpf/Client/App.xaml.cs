using System.Windows;
using System.Windows.Threading;
using System;
using System.Threading;
using System.Text;
using System.Security.Cryptography;
using QQTang.Launcher.Wpf;

namespace QQTang.ClientLauncher
{
    public partial class App : Application
    {
        protected override async void OnStartup(StartupEventArgs e)
        {
            DispatcherUnhandledException += OnDispatcherUnhandledException;
            base.OnStartup(e);
            var core = new LauncherCoreClient(AppDomain.CurrentDomain.BaseDirectory);
            try
            {
                if (Array.IndexOf(e.Args, "--register") >= 0)
                {
                    new RegistrationWindow(core).ShowDialog();
                    return;
                }
                // Prevent overlapping startup attempts for this installation only.
                string key;
                using (var hash = SHA256.Create()) key = BitConverter.ToString(hash.ComputeHash(Encoding.UTF8.GetBytes(core.Root.ToUpperInvariant()))).Replace("-", "");
                bool created;
                using (var mutex = new Mutex(true, "Local\\QQTang.Startup." + key, out created))
                {
                    if (!created) return;
                    try { await new StartupWindow(core).RunAsync(); }
                    finally { mutex.ReleaseMutex(); }
                }
            }
            catch (Exception exception)
            {
                MessageBox.Show(exception.Message, "堂屿旧梦", MessageBoxButton.OK, MessageBoxImage.Error);
            }
            finally { Shutdown(); }
        }

        private static void OnDispatcherUnhandledException(object sender, DispatcherUnhandledExceptionEventArgs e)
        {
            MessageBox.Show("启动器发生未处理错误：" + e.Exception.Message, "堂屿旧梦客户端", MessageBoxButton.OK, MessageBoxImage.Error);
            e.Handled = true;
        }
    }
}
