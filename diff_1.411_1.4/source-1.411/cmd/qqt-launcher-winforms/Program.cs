using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;

[assembly: System.Reflection.AssemblyCompany("堂屿旧梦玩家自制")]
[assembly: System.Reflection.AssemblyCopyright("堂屿旧梦玩家自制")]

namespace QQTangLauncher
{
    internal enum LauncherModule { Server, Client }

    internal sealed class NetworkSettings
    {
        public int schema_version { get; set; }
        public string mode { get; set; }
        public string server_ip { get; set; }
        public string client_server_ip { get; set; }
        public bool gm_remote { get; set; }
    }

    internal sealed class CoreStatus
    {
        public bool server_running { get; set; }
        public int server_pid { get; set; }
        public int client_count { get; set; }
        public NetworkSettings settings { get; set; }
        public string gm_url { get; set; }
    }

    internal sealed class CoreResponse
    {
        public bool ok { get; set; }
        public string message { get; set; }
        public CoreStatus status { get; set; }
        public string[] ip_candidates { get; set; }
        public string diagnostic_path { get; set; }
    }

    internal sealed class CoreCallResult
    {
        public CoreResponse Response;
        public string Error;
    }

    internal static class Program
    {
        [STAThread]
        private static void Main()
        {
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
#if SERVER_LAUNCHER
            Application.Run(new LauncherForm(LauncherModule.Server));
#elif CLIENT_LAUNCHER
            Application.Run(new LauncherForm(LauncherModule.Client));
#else
            Application.Run(new LauncherForm(LauncherModule.Client));
#endif
        }
    }

    internal sealed class LauncherForm : Form
    {
        private static readonly Color Primary = Color.FromArgb(20, 148, 211);
        private static readonly Color PrimaryDark = Color.FromArgb(11, 103, 159);
        private static readonly Color SoftBlue = Color.FromArgb(230, 247, 255);
        private static readonly Color TextColor = Color.FromArgb(23, 55, 78);
        private static readonly Color Muted = Color.FromArgb(77, 112, 134);
        private static readonly Color Danger = Color.FromArgb(222, 78, 78);
        private static readonly Color Success = Color.FromArgb(42, 157, 100);
        private static readonly Color Stopped = Color.FromArgb(118, 134, 145);

        private readonly LauncherModule module;
        private readonly string root;
        private readonly string corePath;
        private readonly JavaScriptSerializer serializer = new JavaScriptSerializer();
        private readonly Timer statusTimer = new Timer();
        private bool busy;
        private bool statusPending;

        private ComboBox mode;
        private ComboBox serverIP;
        private CheckBox gmRemote;
        private Label serverHelp;
        private Label serverState;
        private Label serverAddress;
        private TextBox clientIP;
        private Label clientState;
        private RadioButton fps45;
        private RadioButton fps60;
        private RadioButton fps144;
        private RadioButton fps300;
        private CheckBox showFPS;
        private TextBox registerUIN;
        private TextBox registerNickname;
        private ComboBox registerGender;
        private TextBox registerPass;
        private TextBox registerConfirm;
        private TextBox gmUser;
        private TextBox gmPass;
        private Button saveGM;
        private Label gmURL;
        private TextBox status;

        public LauncherForm(LauncherModule module)
        {
            this.module = module;
            root = AppDomain.CurrentDomain.BaseDirectory.TrimEnd(Path.DirectorySeparatorChar);
            corePath = Path.Combine(root, "runtime", "bin", "qqt-launcher-core.exe");
            BuildUI();
            if (module != LauncherModule.Client) PopulateIPCandidates(null);
            Shown += async delegate
            {
                if (!File.Exists(corePath))
                {
                    ShowFailure("启动器组件缺失：" + corePath);
                    return;
                }
                await RefreshStatus(true);
                statusTimer.Interval = 1500;
                statusTimer.Tick += async delegate { await RefreshStatus(false); };
                statusTimer.Start();
            };
            FormClosing += delegate { statusTimer.Stop(); };
        }

        private void BuildUI()
        {
            if (module == LauncherModule.Client)
            {
                BuildClientGameUI();
                return;
            }

            Text = "堂屿旧梦怀旧版启动器";
            Text = "QQTang - " + (module == LauncherModule.Server ? "Server" : "Client");
            StartPosition = FormStartPosition.CenterScreen;
            ClientSize = module == LauncherModule.Client ? new Size(1000, 300) : new Size(1000, 945);
            MinimumSize = module == LauncherModule.Client ? new Size(1016, 339) : new Size(1016, 984);
            Font = new Font("Microsoft YaHei UI", 10F);
            BackColor = Color.FromArgb(244, 249, 252);
            // Controls are created dynamically below. Keep autoscaling disabled
            // until the entire tree exists; otherwise WinForms scales the form
            // first and leaves subsequently added controls at 96-DPI sizes.
            AutoScaleMode = AutoScaleMode.None;
            try { Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath); } catch { }

            var accent = new Panel { Location = new Point(0, 0), Size = new Size(8, ClientSize.Height), Anchor = AnchorStyles.Top | AnchorStyles.Bottom | AnchorStyles.Left, BackColor = Primary };
            Controls.Add(accent);
            Controls.Add(new Label { Text = "堂屿旧梦怀旧版", Font = new Font("Microsoft YaHei UI", 20F, FontStyle.Bold), ForeColor = PrimaryDark, AutoSize = true, Location = new Point(28, 18) });
            if (module != LauncherModule.Client)
            {
                var sourceLink = new LinkLabel
                {
                    Text = "本项目永久免费 · 从 GitHub 获取",
                    Font = new Font("Microsoft YaHei UI", 10F, FontStyle.Bold),
                    LinkColor = Color.FromArgb(220, 91, 48), ActiveLinkColor = Danger, AutoSize = true, Location = new Point(300, 30)
                };
                sourceLink.LinkClicked += delegate
                {
                    try { Process.Start(new ProcessStartInfo("https://github.com/kuuhaku1314/qqtang") { UseShellExecute = true }); }
                    catch (Exception ex) { ShowFailure("打开项目主页失败：" + ex.Message); }
                };
                Controls.Add(sourceLink);
                Controls.Add(new Label { Text = "服务端和客户端独立启停；适用于 Windows 10 / 11。", ForeColor = Muted, AutoSize = true, Location = new Point(31, 68) });
            }

            var serverGroup = Group("服务端", new Point(28, 105), new Size(944, 225));
            serverState = LabelAt("● 未运行", 820, 32, 0, true, Stopped);
            serverGroup.Controls.Add(serverState);
            serverGroup.Controls.Add(LabelAt("监听模式", 20, 39));
            mode = new ComboBox { DropDownStyle = ComboBoxStyle.DropDownList, Location = new Point(125, 30), Size = new Size(270, 34) };
            mode.Items.AddRange(new object[] { "仅本机", "局域网", "公网部署" });
            mode.SelectedIndex = 0;
            mode.SelectedIndexChanged += delegate { UpdateMode(); };
            serverGroup.Controls.Add(mode);
            serverGroup.Controls.Add(LabelAt("公布 IP", 20, 87));
            serverIP = new ComboBox { DropDownStyle = ComboBoxStyle.DropDown, Location = new Point(125, 78), Size = new Size(270, 34) };
            serverIP.TextChanged += delegate { UpdateAddressText(); };
            serverGroup.Controls.Add(serverIP);
            serverHelp = LabelAt("", 440, 73, 460, false, Muted);
            serverHelp.Size = new Size(460, 60);
            serverGroup.Controls.Add(serverHelp);
            gmRemote = new CheckBox { Text = "允许远程访问 GM 后台", Location = new Point(20, 127), Size = new Size(300, 32) };
            gmRemote.CheckedChanged += delegate { UpdateRemoteGMControls(); };
            serverGroup.Controls.Add(gmRemote);

            var startServer = ButtonAt("启动服务端", 20, 170, 165, 42, Primary, Color.White);
            var stopServer = ButtonAt("停止服务端", 195, 170, 165, 42, Danger, Color.White);
            var copyServer = ButtonAt("复制服务器地址", 370, 170, 175, 42, SoftBlue, PrimaryDark);
            startServer.Click += async delegate { await StartServer(); };
            stopServer.Click += async delegate { await RunOperation("停止 堂屿旧梦服务端", "-action", "stop-server"); };
            copyServer.Click += delegate { if (!String.IsNullOrWhiteSpace(serverIP.Text)) Clipboard.SetText(serverIP.Text.Trim()); };
            serverGroup.Controls.AddRange(new Control[] { startServer, stopServer, copyServer });
            serverAddress = LabelAt("客户端使用：127.0.0.1", 600, 180, 0, false, PrimaryDark);
            serverGroup.Controls.Add(serverAddress);

            var clientGroup = Group("游戏客户端", new Point(28, 342), new Size(944, 180));
            clientState = LabelAt("● 0 个运行中", 810, 38, 0, true, Stopped);
            clientGroup.Controls.Add(clientState);
            clientIP = new TextBox { Visible = false, Text = "127.0.0.1" };
            clientGroup.Controls.Add(LabelAt("最大帧率", 20, 55));
            fps45 = FrameRateOption("45", 145, 46, false);
            fps60 = FrameRateOption("60", 215, 46, false);
            fps144 = FrameRateOption("144", 285, 46, true);
            fps300 = FrameRateOption("300", 370, 46, false);
            showFPS = new CheckBox { Text = "显示 FPS", Location = new Point(475, 45), Size = new Size(125, 32), Checked = false };
            clientGroup.Controls.AddRange(new Control[] { fps45, fps60, fps144, fps300, showFPS });
            var startClient = ButtonAt("启动一个客户端", 20, 110, 180, 42, Primary, Color.White);
            var stopClients = ButtonAt("停止所有客户端", 210, 110, 180, 42, Danger, Color.White);
            var openRegistration = ButtonAt("注册账号", 400, 110, 160, 42, SoftBlue, PrimaryDark);
            startClient.Click += async delegate
            {
                await RunOperation(
                    "\u542f\u52a8 QQ\u5802\u5ba2\u6237\u7aef", "-action", "start-client",
                    "-max-fps", SelectedFrameRate().ToString(), "-show-fps=" + showFPS.Checked.ToString().ToLowerInvariant());
            };
            stopClients.Click += async delegate { await RunOperation("停止所有 堂屿旧梦客户端", "-action", "stop-clients"); };
            openRegistration.Click += delegate { OpenRegistrationDialog(); };
            clientGroup.Controls.AddRange(new Control[] { startClient, stopClients, openRegistration });
            var multiHelp = LabelAt("需要多开时重复点击“启动一个客户端”；\r\n每次启动可选择不同帧率。", 590, 103, 320, false, Muted);
            multiHelp.Size = new Size(320, 65);
            clientGroup.Controls.Add(multiHelp);

            var gmGroup = Group("GM 后台", new Point(28, 574), new Size(944, 130));
            gmGroup.Controls.Add(LabelAt("远程账号", 20, 42));
            gmUser = new TextBox { Location = new Point(150, 33), Size = new Size(140, 34), Text = "admin" };
            gmGroup.Controls.Add(gmUser);
            gmGroup.Controls.Add(LabelAt("远程密码", 315, 42));
            gmPass = new TextBox { Location = new Point(410, 33), Size = new Size(165, 34), UseSystemPasswordChar = true };
            gmGroup.Controls.Add(gmPass);
            saveGM = ButtonAt("保存密码", 600, 31, 165, 38, SoftBlue, PrimaryDark);
            saveGM.Click += async delegate { await SaveGM(); };
            gmGroup.Controls.Add(saveGM);
            gmURL = LabelAt("本机地址：http://127.0.0.1:18100/gm/（本机访问无需密码）", 20, 90, 0, false, PrimaryDark);
            gmGroup.Controls.Add(gmURL);
            var openGM = ButtonAt("打开 GM", 810, 80, 105, 38, PrimaryDark, Color.White);
            openGM.Click += delegate
            {
                try { Process.Start(new ProcessStartInfo(gmURL.Tag as string ?? "http://127.0.0.1:18100/gm/") { UseShellExecute = true }); }
                catch (Exception ex) { ShowFailure("打开 GM 失败：" + ex.Message); }
            };
            gmGroup.Controls.Add(openGM);

            if (module == LauncherModule.Server)
            {
                clientGroup.Visible = false;
            }
            else if (module == LauncherModule.Client)
            {
                serverGroup.Visible = false; gmGroup.Visible = false;
                clientGroup.Location = new Point(28, 88);
            }

            status = new TextBox
            {
                Location = new Point(28, 757), Size = new Size(944, 146), Multiline = true, ReadOnly = true,
                ScrollBars = ScrollBars.Vertical, BackColor = Color.White, ForeColor = TextColor,
                BorderStyle = BorderStyle.FixedSingle, Anchor = AnchorStyles.Top | AnchorStyles.Bottom | AnchorStyles.Left | AnchorStyles.Right,
                Visible = module != LauncherModule.Client
            };
            if (module != LauncherModule.Client)
            {
                Controls.Add(LabelAt("状态与诊断", 30, 723, 0, true, PrimaryDark));
                Controls.Add(LabelAt("错误会写入 runtime\\logs\\launcher-ui.log", 480, 723, 0, false, Muted));
                Controls.Add(status);
                Controls.Add(LabelAt("详细日志：runtime\\logs\\launcher-ui.log；服务端日志：runtime\\logs\\local-server.stderr.log", 28, 915, 0, false, Muted));
            }

            UpdateMode();
            UpdateRemoteGMControls();
            AutoScaleDimensions = new SizeF(96F, 96F);
            AutoScaleMode = AutoScaleMode.Dpi;
            PerformAutoScale();
        }

        private void BuildClientGameUI()
        {
            Text = "堂屿旧梦怀旧版";
            StartPosition = FormStartPosition.CenterScreen;
            ClientSize = new Size(760, 270);
            MinimumSize = MaximumSize = new Size(760, 270);
            FormBorderStyle = FormBorderStyle.None;
            Font = new Font("Microsoft YaHei UI", 10F);
            BackColor = Color.FromArgb(102, 210, 246);
            AutoScaleMode = AutoScaleMode.None;
            DoubleBuffered = true;
            try { Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath); } catch { }
            Paint += delegate(object sender, PaintEventArgs e) { PaintGameBackdrop(e.Graphics, ClientRectangle); };
            Resize += delegate { ApplyRoundedRegion(this, 20); };
            MouseDown += BeginWindowDrag;
            ApplyRoundedRegion(this, 20);

            var minimize = CreateCircleButton("−", new Point(690, 12), Color.FromArgb(20, 144, 222));
            minimize.Click += delegate { WindowState = FormWindowState.Minimized; };
            var close = CreateCircleButton("×", new Point(724, 12), Color.FromArgb(255, 174, 20));
            close.Click += delegate { Close(); };
            Controls.Add(minimize);
            Controls.Add(close);

            var title = new Label { Text = "堂屿旧梦", Font = new Font("Microsoft YaHei UI", 34F, FontStyle.Bold), ForeColor = Color.FromArgb(255, 157, 12), BackColor = Color.Transparent, AutoSize = true, Location = new Point(270, 61) };
            var subtitle = new Label { Text = "怀 旧 版", Font = new Font("Microsoft YaHei UI", 12F, FontStyle.Bold), ForeColor = Color.FromArgb(16, 109, 178), BackColor = Color.Transparent, AutoSize = true, Location = new Point(320, 127) };
            title.MouseDown += BeginWindowDrag;
            subtitle.MouseDown += BeginWindowDrag;
            Controls.Add(title);
            Controls.Add(subtitle);

            var startClient = CreateGameButton("启动游戏", 30, 72, 150, 44);
            var openRegistration = CreateGameButton("注册账号", 30, 124, 150, 40);
            var stopClients = CreateGameButton("停止全部", 30, 172, 150, 36, true);
            startClient.Click += async delegate
            {
                await RunOperation("启动 堂屿旧梦客户端", "-action", "start-client",
                    "-max-fps", SelectedFrameRate().ToString(), "-show-fps=" + showFPS.Checked.ToString().ToLowerInvariant());
            };
            openRegistration.Click += delegate { OpenRegistrationDialog(); };
            stopClients.Click += async delegate { await RunOperation("停止所有 堂屿旧梦客户端", "-action", "stop-clients"); };
            Controls.Add(startClient);
            Controls.Add(openRegistration);
            Controls.Add(stopClients);
            Controls.Add(new Label { Text = "帧率选择", Font = new Font("Microsoft YaHei UI", 11F, FontStyle.Bold), ForeColor = Color.FromArgb(12, 83, 139), BackColor = Color.Transparent, AutoSize = true, Location = new Point(590, 62) });
            fps45 = CreateGameRadio("45", 592, 94, false);
            fps60 = CreateGameRadio("60", 592, 122, false);
            fps144 = CreateGameRadio("144", 592, 150, true);
            fps300 = CreateGameRadio("300", 592, 178, false);
            showFPS = new CheckBox { Text = "显示 FPS", Location = new Point(585, 212), Size = new Size(120, 30), Checked = false, BackColor = Color.Transparent, ForeColor = Color.FromArgb(12, 83, 139) };
            Controls.AddRange(new Control[] { fps45, fps60, fps144, fps300, showFPS });

            clientState = new Label { Text = "暂无客户端运行", Font = new Font("Microsoft YaHei UI", 9F, FontStyle.Bold), ForeColor = Color.FromArgb(12, 83, 139), BackColor = Color.Transparent, AutoSize = true, Location = new Point(282, 174) };
            Controls.Add(clientState);
            Controls.Add(new Label { Text = "选择帧率后点击启动游戏", ForeColor = Color.FromArgb(42, 118, 162), BackColor = Color.Transparent, AutoSize = true, Location = new Point(270, 203) });
            clientIP = new TextBox { Visible = false, Text = "127.0.0.1" };
            status = new TextBox { Visible = false };
        }

        private Button CreateGameButton(string text, int x, int y, int width, int height, bool secondary = false)
        {
            var button = new Button
            {
                Text = text, Location = new Point(x, y), Size = new Size(width, height),
                FlatStyle = FlatStyle.Flat, BackColor = secondary ? Color.FromArgb(66, 164, 213) : Color.FromArgb(16, 126, 205),
                ForeColor = Color.White, Font = new Font("Microsoft YaHei UI", secondary ? 9F : 11F, FontStyle.Bold),
                Cursor = Cursors.Hand, TabStop = false, UseVisualStyleBackColor = false
            };
            button.FlatAppearance.BorderSize = 1;
            button.FlatAppearance.BorderColor = Color.FromArgb(225, 250, 255);
            button.FlatAppearance.MouseOverBackColor = Color.FromArgb(34, 151, 222);
            ApplyRoundedRegion(button, 12);
            return button;
        }

        private RadioButton CreateGameRadio(string text, int x, int y, bool selected)
        {
            return new RadioButton { Text = text, Location = new Point(x, y), Size = new Size(85, 26), Checked = selected, BackColor = Color.Transparent, ForeColor = Color.FromArgb(12, 83, 139), Font = new Font("Microsoft YaHei UI", 10F, FontStyle.Bold) };
        }

        private Button CreateCircleButton(string text, Point location, Color color)
        {
            var button = new Button { Text = text, Location = location, Size = new Size(28, 28), FlatStyle = FlatStyle.Flat, BackColor = color, ForeColor = Color.White, Font = new Font("Microsoft YaHei UI", 11F, FontStyle.Bold), TabStop = false, Cursor = Cursors.Hand };
            button.FlatAppearance.BorderSize = 1;
            button.FlatAppearance.BorderColor = Color.White;
            using (var path = new GraphicsPath()) { path.AddEllipse(0, 0, 27, 27); button.Region = new Region(path); }
            return button;
        }
        private void PaintGameBackdrop(Graphics graphics, Rectangle bounds)
        {
            graphics.SmoothingMode = SmoothingMode.AntiAlias;
            using (var brush = new LinearGradientBrush(bounds, Color.FromArgb(96, 207, 246), Color.FromArgb(204, 247, 255), 15F))
            {
                graphics.FillRectangle(brush, bounds);
            }
            using (var glow = new SolidBrush(Color.FromArgb(90, 255, 255, 255)))
            {
                graphics.FillEllipse(glow, 210, 36, 315, 190);
                graphics.FillEllipse(glow, -20, 5, 190, 100);
                graphics.FillEllipse(glow, 520, -30, 190, 100);
            }
            using (var bubble = new SolidBrush(Color.FromArgb(135, 255, 255, 255)))
            {
                graphics.FillEllipse(bubble, 205, 34, 10, 10);
                graphics.FillEllipse(bubble, 232, 54, 6, 6);
                graphics.FillEllipse(bubble, 518, 54, 8, 8);
                graphics.FillEllipse(bubble, 548, 208, 12, 12);
            }
            using (var pen = new Pen(Color.FromArgb(26, 137, 195), 2F))
            {
                using (var borderPath = RoundedPath(new Rectangle(1, 1, bounds.Width - 3, bounds.Height - 3), 18)) graphics.DrawPath(pen, borderPath);
            }
        }

        private static void ApplyRoundedRegion(Control control, int radius)
        {
            if (control.Width <= 0 || control.Height <= 0) return;
            using (var path = RoundedPath(new Rectangle(0, 0, control.Width, control.Height), radius))
            {
                var old = control.Region;
                control.Region = new Region(path);
                if (old != null) old.Dispose();
            }
        }

        private static GraphicsPath RoundedPath(Rectangle rectangle, int radius)
        {
            var path = new GraphicsPath();
            var diameter = radius * 2;
            var arc = new Rectangle(rectangle.Location, new Size(diameter, diameter));
            path.AddArc(arc, 180, 90);
            arc.X = rectangle.Right - diameter;
            path.AddArc(arc, 270, 90);
            arc.Y = rectangle.Bottom - diameter;
            path.AddArc(arc, 0, 90);
            arc.X = rectangle.Left;
            path.AddArc(arc, 90, 90);
            path.CloseFigure();
            return path;
        }

        private void BeginWindowDrag(object sender, MouseEventArgs e)
        {
            if (e.Button != MouseButtons.Left) return;
            var control = sender as Control;
            var form = control == null ? this : control.FindForm();
            if (form == null) return;
            ReleaseCapture();
            SendMessage(form.Handle, 0xA1, new IntPtr(0x2), IntPtr.Zero);
        }

        [DllImport("user32.dll")]
        private static extern bool ReleaseCapture();

        [DllImport("user32.dll")]
        private static extern IntPtr SendMessage(IntPtr hWnd, int msg, IntPtr wParam, IntPtr lParam);

        private GroupBox Group(string title, Point location, Size size)
        {
            var group = new GroupBox { Text = "  " + title + "  ", Location = location, Size = size, BackColor = Color.White, ForeColor = TextColor };
            Controls.Add(group);
            return group;
        }

        private Label LabelAt(string text, int x, int y, int width = 0, bool bold = false, Color? color = null)
        {
            var label = new Label { Text = text, Location = new Point(x, y), AutoSize = width == 0, ForeColor = color ?? TextColor };
            if (width > 0) label.Size = new Size(width, 28);
            if (bold) label.Font = new Font("Microsoft YaHei UI", 10F, FontStyle.Bold);
            return label;
        }

        private Button ButtonAt(string text, int x, int y, int width, int height, Color back, Color fore)
        {
            var button = new Button
            {
                Text = text,
                Location = new Point(x, y),
                Size = new Size(width, height),
                FlatStyle = FlatStyle.Flat,
                BackColor = back,
                ForeColor = fore,
                Cursor = Cursors.Hand,
                UseVisualStyleBackColor = false
            };
            button.FlatAppearance.BorderSize = 0;
            return button;
        }

        private RadioButton FrameRateOption(string text, int x, int y, bool selected)
        {
            return new RadioButton
            {
                Text = text,
                Location = new Point(x, y),
                Size = new Size(text.Length > 2 ? 80 : 65, 32),
                Checked = selected,
                AutoCheck = true
            };
        }

        private int SelectedFrameRate()
        {
            if (fps45.Checked) return 45;
            if (fps60.Checked) return 60;
            if (fps300.Checked) return 300;
            return 144;
        }

        private void PopulateIPCandidates(IEnumerable<string> values)
        {
            var current = serverIP == null ? "" : serverIP.Text;
            var candidates = new SortedSet<string>(StringComparer.OrdinalIgnoreCase);
            if (values != null) foreach (var value in values) if (!String.IsNullOrWhiteSpace(value)) candidates.Add(value);
            try
            {
                foreach (var network in NetworkInterface.GetAllNetworkInterfaces())
                {
                    if (network.OperationalStatus != OperationalStatus.Up || network.NetworkInterfaceType == NetworkInterfaceType.Loopback) continue;
                    foreach (var address in network.GetIPProperties().UnicastAddresses)
                    {
                        if (address.Address.AddressFamily == AddressFamily.InterNetwork && IsPrivate(address.Address)) candidates.Add(address.Address.ToString());
                    }
                }
            }
            catch { }
            serverIP.Items.Clear();
            foreach (var candidate in candidates) serverIP.Items.Add(candidate);
            if (!String.IsNullOrWhiteSpace(current)) serverIP.Text = current;
        }

        private static bool IsPrivate(IPAddress address)
        {
            var b = address.GetAddressBytes();
            return b.Length == 4 && (b[0] == 10 || (b[0] == 172 && b[1] >= 16 && b[1] <= 31) || (b[0] == 192 && b[1] == 168));
        }

        private void UpdateMode()
        {
            if (mode.SelectedIndex == 0)
            {
                serverIP.Text = "127.0.0.1";
                serverIP.Enabled = false;
                serverHelp.Text = "只允许本机连接\r\n监听：127.0.0.1";
                gmRemote.Checked = false;
                gmRemote.Enabled = false;
            }
            else if (mode.SelectedIndex == 1)
            {
                serverIP.Enabled = true;
                if (!IsPrivateText(serverIP.Text) && serverIP.Items.Count > 0) serverIP.Text = serverIP.Items[0].ToString();
                serverHelp.Text = "监听所有网卡：0.0.0.0\r\n请选择好友可访问的局域网 IP";
                gmRemote.Enabled = true;
            }
            else
            {
                serverIP.Enabled = true;
                if (IsPrivateText(serverIP.Text) || serverIP.Text.Trim() == "127.0.0.1") serverIP.Text = "";
                serverHelp.Text = "监听所有网卡：0.0.0.0\r\n填写公网 IP 或域名，并自行开放端口";
                gmRemote.Enabled = true;
            }
            UpdateAddressText();
            UpdateRemoteGMControls();
        }

        private void UpdateRemoteGMControls()
        {
            var enabled = gmRemote != null && gmRemote.Enabled && gmRemote.Checked;
            if (gmUser != null) gmUser.Enabled = enabled;
            if (gmPass != null) gmPass.Enabled = enabled;
            if (saveGM != null) saveGM.Enabled = enabled;
        }

        private bool IsPrivateText(string value)
        {
            IPAddress address;
            return IPAddress.TryParse(value.Trim(), out address) && IsPrivate(address);
        }

        private string ModeValue()
        {
            return mode.SelectedIndex == 1 ? "lan-host" : mode.SelectedIndex == 2 ? "remote-host" : "local";
        }

        private void UpdateAddressText()
        {
            if (serverAddress != null) serverAddress.Text = "客户端使用：" + (String.IsNullOrWhiteSpace(serverIP.Text) ? "尚未填写" : serverIP.Text.Trim());
        }

        private async Task StartServer()
        {
            var publish = serverIP.Text.Trim();
            IPAddress parsed;
            var isIPv4 = IPAddress.TryParse(publish, out parsed) && parsed.AddressFamily == AddressFamily.InterNetwork;
            var isDNSName = Uri.CheckHostName(publish) == UriHostNameType.Dns;
            if (!isIPv4 && !(ModeValue() == "remote-host" && isDNSName))
            {
                ShowFailure(ModeValue() == "remote-host" ? "公网公布地址必须是有效的 IPv4 地址或域名。" : "公布 IP 必须是有效的 IPv4 地址。");
                return;
            }
            var arguments = new List<string> { "-action", "start-server", "-mode", ModeValue(), "-server-ip", publish, "-client-ip", publish };
            if (gmRemote.Checked) arguments.Add("-gm-remote");
            await RunOperation("启动 堂屿旧梦服务端", arguments.ToArray());
        }

        private void OpenRegistrationDialog()
        {
            if (busy) return;
            using (var registration = new Form
            {
                Text = "注册 堂屿旧梦账号", StartPosition = FormStartPosition.CenterParent,
                ClientSize = new Size(600, 390), FormBorderStyle = FormBorderStyle.None,
                MaximizeBox = false, MinimizeBox = false, ShowInTaskbar = false,
                Font = new Font("Microsoft YaHei UI", 10F), BackColor = Color.FromArgb(102, 210, 246),
                AutoScaleMode = AutoScaleMode.None
            })
            {
                try { registration.Icon = Icon; } catch { }
                registration.Paint += delegate(object sender, PaintEventArgs e) { PaintGameBackdrop(e.Graphics, registration.ClientRectangle); };
                registration.Resize += delegate { ApplyRoundedRegion(registration, 20); };
                registration.MouseDown += BeginWindowDrag;
                ApplyRoundedRegion(registration, 20);

                var close = CreateCircleButton("×", new Point(558, 12), Color.FromArgb(255, 174, 20));
                close.Click += delegate { registration.Close(); };
                registration.Controls.Add(close);
                var title = new Label { Text = "注册账号", Font = new Font("Microsoft YaHei UI", 24F, FontStyle.Bold), ForeColor = Color.FromArgb(255, 157, 12), BackColor = Color.Transparent, AutoSize = true, Location = new Point(32, 25) };
                var help = new Label { Text = "创建属于你的 堂屿旧梦怀旧版账号", Font = new Font("Microsoft YaHei UI", 10F, FontStyle.Bold), ForeColor = Color.FromArgb(12, 83, 139), BackColor = Color.Transparent, AutoSize = true, Location = new Point(34, 76) };
                title.MouseDown += BeginWindowDrag;
                help.MouseDown += BeginWindowDrag;
                registration.Controls.Add(title);
                registration.Controls.Add(help);

                registration.Controls.Add(GameFieldLabel("账号", 42, 125));
                registerUIN = GameTextBox(132, 116, 180, false, 10);
                registration.Controls.Add(registerUIN);
                registration.Controls.Add(GameFieldLabel("昵称", 335, 125));
                registerNickname = GameTextBox(390, 116, 165, false, 16);
                registration.Controls.Add(registerNickname);

                registration.Controls.Add(GameFieldLabel("性别", 42, 181));
                registerGender = new ComboBox { DropDownStyle = ComboBoxStyle.DropDownList, Location = new Point(132, 172), Size = new Size(180, 34), FlatStyle = FlatStyle.Flat, BackColor = Color.White };
                registerGender.Items.AddRange(new object[] { "女性", "男性" });
                registerGender.SelectedIndex = 0;
                registration.Controls.Add(registerGender);
                registration.Controls.Add(GameFieldLabel("密码", 335, 181));
                registerPass = GameTextBox(390, 172, 165, true, 16);
                registration.Controls.Add(registerPass);

                registration.Controls.Add(GameFieldLabel("确认密码", 42, 237));
                registerConfirm = GameTextBox(132, 228, 180, true, 16);
                registration.Controls.Add(registerConfirm);
                var registerButton = CreateGameButton("立即注册", 350, 226, 125, 40);
                var cancelButton = CreateGameButton("取消", 485, 226, 70, 40, true);
                cancelButton.DialogResult = DialogResult.Cancel;
                registration.Controls.Add(registerButton);
                registration.Controls.Add(cancelButton);
                registration.Controls.Add(new Label { Text = "昵称通常最多 8 个汉字 · 密码为 6–16 位英文、数字或符号", ForeColor = Color.FromArgb(42, 118, 162), BackColor = Color.Transparent, AutoSize = true, Location = new Point(42, 300) });
                registration.Controls.Add(new Label { Text = "新账号将从初始等级和 0 战绩开始", ForeColor = Color.FromArgb(42, 118, 162), BackColor = Color.Transparent, AutoSize = true, Location = new Point(42, 327) });

                registerButton.Click += async delegate
                {
                    var submittedPassword = registerPass.Text;
                    registerButton.Enabled = false;
                    await RegisterAccount();
                    registerButton.Enabled = true;
                    if (submittedPassword.Length > 0 && registerPass.Text.Length == 0 && registerConfirm.Text.Length == 0) registration.Close();
                };
                registration.AcceptButton = registerButton;
                registration.CancelButton = cancelButton;
                registration.ShowDialog(this);
            }
        }

        private Label GameFieldLabel(string text, int x, int y)
        {
            return new Label { Text = text, AutoSize = true, Location = new Point(x, y), ForeColor = Color.FromArgb(12, 83, 139), BackColor = Color.Transparent, Font = new Font("Microsoft YaHei UI", 10F, FontStyle.Bold) };
        }

        private TextBox GameTextBox(int x, int y, int width, bool password, int maxLength)
        {
            return new TextBox { Location = new Point(x, y), Size = new Size(width, 34), BorderStyle = BorderStyle.FixedSingle, BackColor = Color.White, UseSystemPasswordChar = password, MaxLength = maxLength };
        }

        private async Task RegisterAccount()
        {
            uint uin;
            var nickname = registerNickname.Text.Trim();
            var password = registerPass.Text;
            if (!UInt32.TryParse(registerUIN.Text.Trim(), out uin) || uin == 0)
            {
                ShowFailure("账号必须是 1–4294967295 的整数。");
                return;
            }
            if (String.IsNullOrWhiteSpace(nickname))
            {
                ShowFailure("昵称不能为空。");
                return;
            }
            if (password.Length < 6 || password.Length > 16 || password.Any(ch => ch < 0x21 || ch > 0x7e))
            {
                ShowFailure("密码必须为 6–16 位可打印 ASCII 字符。");
                return;
            }
            if (password != registerConfirm.Text)
            {
                ShowFailure("两次输入的密码不一致。");
                return;
            }
            if (busy) return;
            busy = true;
            AppendStatus("注册 堂屿旧梦账号\r\n正在连接当前游戏服务器……");
            var succeeded = false;
            try
            {
                var arguments = new[] { "-action", "register-account", "-register-uin", uin.ToString(), "-nickname", nickname, "-gender", registerGender.SelectedIndex.ToString(), "-password-stdin" };
                var result = await Task.Run(() => CallCore(arguments, password + Environment.NewLine, 25));
                if (result.Response != null) ApplyResponse(result.Response, true);
                if (result.Response == null || !result.Response.ok)
                {
                    ShowFailure(result.Error ?? (result.Response == null ? "注册组件没有返回结果。" : result.Response.message));
                    return;
                }
                succeeded = true;
                registerPass.Clear();
                registerConfirm.Clear();
                MessageBox.Show(this, result.Response.message ?? "注册请求已处理。", "注册结果", MessageBoxButtons.OK, MessageBoxIcon.Information);
            }
            finally
            {
                busy = false;
            }
            if (succeeded) await RefreshStatus(false);
        }

        private async Task SaveGM()
        {
            if (String.IsNullOrWhiteSpace(gmUser.Text))
            {
                ShowFailure("远程 GM 用户名不能为空。");
                return;
            }
            if (String.IsNullOrEmpty(gmPass.Text))
            {
                ShowFailure("远程 GM 密码不能为空。");
                return;
            }
            await RunOperation("保存远程 GM 密码", new[] { "-action", "save-gm", "-username", gmUser.Text.Trim(), "-password-stdin" }, gmPass.Text + Environment.NewLine);
        }

        private async Task RunOperation(string title, params string[] arguments)
        {
            await RunOperation(title, arguments, null);
        }

        private async Task RunOperation(string title, string[] arguments, string stdin)
        {
            if (busy) return;
            busy = true;
            AppendStatus(title + "\r\n请稍候……");
            try
            {
                var result = await Task.Run(() => CallCore(arguments, stdin, arguments.Contains("start-client") ? 60 : 25));
                if (result.Response != null) ApplyResponse(result.Response, true);
                if (result.Response == null || !result.Response.ok)
                {
                    ShowFailure(result.Error ?? (result.Response == null ? "启动器组件没有返回结果。" : result.Response.message));
                }
            }
            finally
            {
                busy = false;
            }
            await RefreshStatus(false);
        }

        private async Task RefreshStatus(bool initialize)
        {
            if (busy || statusPending || !File.Exists(corePath)) return;
            statusPending = true;
            try
            {
                var result = await Task.Run(() => CallCore(new[] { "-action", "status" }, null, 8));
                if (result.Response != null && result.Response.ok)
                {
                    ApplyResponse(result.Response, false);
                    if (initialize && result.Response.status != null && result.Response.status.settings != null) ApplySettings(result.Response.status.settings);
                }
                else if (initialize)
                {
                    ShowFailure(result.Error ?? "无法读取启动器状态。");
                }
            }
            finally { statusPending = false; }
        }

        private void ApplySettings(NetworkSettings settings)
        {
            if (settings == null) return;
            if (module == LauncherModule.Client)
            {
                clientIP.Text = settings.client_server_ip ?? settings.server_ip ?? "127.0.0.1";
                return;
            }
            mode.SelectedIndex = settings.mode == "lan-host" ? 1 : settings.mode == "remote-host" ? 2 : 0;
            serverIP.Text = settings.server_ip ?? "127.0.0.1";
            clientIP.Text = settings.client_server_ip ?? settings.server_ip ?? "127.0.0.1";
            gmRemote.Checked = settings.gm_remote && mode.SelectedIndex != 0;
            UpdateMode();
        }

        private void ApplyResponse(CoreResponse response, bool showMessage)
        {
            var s = response.status;
            if (s == null) return;
            if (module == LauncherModule.Client)
            {
                clientState.Text = s.client_count > 0 ? "运行中：" + s.client_count + " 个客户端" : "暂无客户端运行";
                clientState.ForeColor = s.client_count > 0 ? Color.FromArgb(16, 126, 80) : Color.FromArgb(12, 83, 139);
                return;
            }
            PopulateIPCandidates(response.ip_candidates);
            serverState.Text = s.server_running ? "● 正在运行" : "● 未运行";
            serverState.ForeColor = s.server_running ? Success : Stopped;
            clientState.Text = "● " + s.client_count + " 个运行中";
            clientState.ForeColor = s.client_count > 0 ? Success : Stopped;
            var url = String.IsNullOrWhiteSpace(s.gm_url) ? "http://127.0.0.1:18100/gm/" : s.gm_url;
            gmURL.Text = (url.Contains("127.0.0.1") ? "本机地址：" : "GM 地址：") + url + (url.Contains("127.0.0.1") ? "（本机访问无需密码）" : "");
            gmURL.Tag = url;
            var lines = new List<string>();
            lines.Add(s.server_running ? "服务端：正在运行（PID " + s.server_pid + "）" : "服务端：未运行");
            if (s.settings != null)
            {
                var bind = s.settings.mode == "local" ? "127.0.0.1" : "0.0.0.0";
                lines.Add("监听地址：" + bind + "；客户端填写：" + s.settings.server_ip);
            }
            lines.Add("客户端：" + s.client_count + " 个运行中");
            if (showMessage && !String.IsNullOrWhiteSpace(response.message)) lines.Insert(0, response.message);
            status.Text = String.Join(Environment.NewLine, lines);
        }

        private CoreCallResult CallCore(string[] arguments, string stdin, int timeoutSeconds)
        {
            try
            {
                var info = new ProcessStartInfo
                {
                    FileName = corePath,
                    WorkingDirectory = root,
                    UseShellExecute = false,
                    CreateNoWindow = true,
                    RedirectStandardOutput = true,
                    RedirectStandardError = true,
                    StandardOutputEncoding = Encoding.UTF8,
                    StandardErrorEncoding = Encoding.UTF8,
                    RedirectStandardInput = stdin != null,
                    Arguments = JoinArguments(new[] { "-root", root }.Concat(arguments))
                };
                using (var process = Process.Start(info))
                {
                    if (process == null) return new CoreCallResult { Error = "无法启动本地控制器。" };
                    if (stdin != null)
                    {
                        process.StandardInput.Write(stdin);
                        process.StandardInput.Close();
                    }
                    var stdoutTask = process.StandardOutput.ReadToEndAsync();
                    var stderrTask = process.StandardError.ReadToEndAsync();
                    if (!process.WaitForExit(timeoutSeconds * 1000))
                    {
                        try { process.Kill(); } catch { }
                        return new CoreCallResult { Error = "操作超时，已停止本次控制器。服务端和客户端状态会在下一次刷新时重新识别。" };
                    }
                    Task.WaitAll(stdoutTask, stderrTask);
                    var stdout = stdoutTask.Result.Trim();
                    var stderr = stderrTask.Result.Trim();
                    CoreResponse response = null;
                    if (stdout.Length > 0)
                    {
                        try { response = serializer.Deserialize<CoreResponse>(stdout); }
                        catch (Exception ex) { return new CoreCallResult { Error = "控制器返回格式错误：" + ex.Message + Environment.NewLine + stdout }; }
                    }
                    return new CoreCallResult { Response = response, Error = response != null && !response.ok ? response.message : (stderr.Length > 0 ? stderr : null) };
                }
            }
            catch (Exception ex) { return new CoreCallResult { Error = ex.Message }; }
        }

        private static string JoinArguments(IEnumerable<string> values)
        {
            return String.Join(" ", values.Select(QuoteArgument));
        }

        private static string QuoteArgument(string value)
        {
            if (value == null) return "\"\"";
            return "\"" + value.Replace("\\", "\\\\").Replace("\"", "\\\"") + "\"";
        }

        private void AppendStatus(string message)
        {
            status.Text = message;
        }

        private void ShowFailure(string message)
        {
            if (module == LauncherModule.Client)
            {
                status.Text = "失败：" + message;
                MessageBox.Show(this, message, "堂屿旧梦启动器", MessageBoxButtons.OK, MessageBoxIcon.Error);
                return;
            }
            status.Text = "失败：" + message + Environment.NewLine + "诊断日志：" + Path.Combine(root, "runtime", "logs", "launcher-ui.log");
            MessageBox.Show(this, message + Environment.NewLine + Environment.NewLine + "诊断日志：" + Path.Combine(root, "runtime", "logs", "launcher-ui.log"), "堂屿旧梦启动器", MessageBoxButtons.OK, MessageBoxIcon.Error);
        }
    }
}
