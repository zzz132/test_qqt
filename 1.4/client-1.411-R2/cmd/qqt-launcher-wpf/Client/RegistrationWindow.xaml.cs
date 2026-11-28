using QQTang.Launcher.Wpf;
using System;
using System.Globalization;
using System.Threading;
using System.Windows;

namespace QQTang.ClientLauncher
{
    public partial class RegistrationWindow : Window
    {
        private readonly LauncherCoreClient core;

        internal RegistrationWindow(LauncherCoreClient coreClient)
        {
            core = coreClient ?? throw new ArgumentNullException("coreClient");
            InitializeComponent();
            Loaded += delegate { UINText.Focus(); };
        }

        private async void SubmitButton_Click(object sender, RoutedEventArgs e)
        {
            uint uin;
            var nickname = NicknameText.Text.Trim();
            var password = PasswordInput.Password;
            if (!UInt32.TryParse(UINText.Text.Trim(), NumberStyles.None, CultureInfo.InvariantCulture, out uin) || uin == 0)
            {
                ShowError("账号必须是 1 至 4294967295 的整数。");
                return;
            }
            if (nickname.Length == 0)
            {
                ShowError("昵称不能为空。");
                return;
            }
            if (password.Length == 0)
            {
                ShowError("密码不能为空。");
                return;
            }
            if (!String.Equals(password, ConfirmPasswordInput.Password, StringComparison.Ordinal))
            {
                ShowError("两次输入的密码不一致。");
                return;
            }

            SubmitButton.IsEnabled = false;
            try
            {
                var result = await core.CallAsync(
                    new[]
                    {
                        "-action", "register-account", "-register-uin", uin.ToString(CultureInfo.InvariantCulture),
                        "-nickname", nickname, "-gender", GenderCombo.SelectedIndex.ToString(CultureInfo.InvariantCulture),
                        "-password-stdin"
                    },
                    password + Environment.NewLine,
                    TimeSpan.FromSeconds(25),
                    CancellationToken.None);
                if (!result.Succeeded)
                {
                    ShowError(result.Error ?? "注册组件没有返回结果。");
                    return;
                }
                PasswordInput.Clear();
                ConfirmPasswordInput.Clear();
                MessageBox.Show(this, result.Response.message ?? "注册请求已处理。", "注册结果", MessageBoxButton.OK, MessageBoxImage.Information);
                DialogResult = true;
            }
            finally
            {
                SubmitButton.IsEnabled = true;
            }
        }

        private void ShowError(string message)
        {
            MessageBox.Show(this, message, "注册账号", MessageBoxButton.OK, MessageBoxImage.Warning);
        }
    }
}
