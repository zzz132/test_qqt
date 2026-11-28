using System.Collections.ObjectModel;
using System.Globalization;
using System.IO;
using System.Text;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using Microsoft.Win32;
using QQTResourceTools.Core.Map;
using Forms = System.Windows.Forms;
using WpfBrush = System.Windows.Media.Brush;
using WpfBrushes = System.Windows.Media.Brushes;
using WpfColor = System.Windows.Media.Color;
using WpfImage = System.Windows.Controls.Image;
using WpfMessageBox = System.Windows.MessageBox;

namespace QQTMapRuleInspector;

public partial class MainWindow : Window
{
    private MapRuleAnalyzer? _analyzer;
    private AnalysisResult? _lastResult;
    private CancellationTokenSource? _previewCts;

    public MainWindow()
    {
        InitializeComponent();
        ClientRootTextBox.Text = FindDefaultClientRoot();
    }

    private void ChooseClientRootClick(object sender, RoutedEventArgs e)
    {
        using var dialog = new Forms.FolderBrowserDialog
        {
            Description = "选择包含 map\\mapDesc.py 的客户端根目录",
            UseDescriptionForTitle = true,
            ShowNewFolderButton = false
        };
        if (Directory.Exists(ClientRootTextBox.Text)) dialog.SelectedPath = ClientRootTextBox.Text;
        if (dialog.ShowDialog() == Forms.DialogResult.OK) ClientRootTextBox.Text = dialog.SelectedPath;
    }

    private async void LoadCatalogClick(object sender, RoutedEventArgs e)
    {
        try
        {
            SetBusy(true, "正在读取客户端地图和内置规则…");
            string clientRoot = ClientRootTextBox.Text;
            MapRuleAnalyzer analyzer = await Task.Run(() => MapRuleAnalyzer.Load(clientRoot));
            _analyzer = analyzer;
            _lastResult = null;
            MapComboBox.ItemsSource = analyzer.Maps;
            MapComboBox.SelectedItem = analyzer.Maps.FirstOrDefault(map => map.Id == 1201) ?? analyzer.Maps.First();
            StatusText.Text = $"已读取 {analyzer.Maps.Count} 张竞技地图。内置规则已应用。";
        }
        catch (Exception ex)
        {
            SetBusy(false, "读取失败。 ");
            ShowError(ex);
        }
        finally
        {
            SetBusy(false, StatusText.Text);
        }
    }

    private void MapSelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (MapComboBox.SelectedItem is not MapEntry map) return;
        UpdateTables(map);
        UpdateMapInfo(map);
            _lastResult = null;
            PreviewSummaryText.Text = "请设置参数后点击“分析当前地图”。";
            PreviewGrid.ItemsSource = null;
            ClearMapPreview("请先分析当前地图。");
    }

    private async void AnalyzeClick(object sender, RoutedEventArgs e)
    {
        try
        {
            if (_analyzer is null) throw new InvalidOperationException("请先读取客户端目录。 ");
            if (MapComboBox.SelectedItem is not MapEntry map) throw new InvalidOperationException("请选择地图。 ");
            uint seed = ParseUInt(SeedTextBox.Text, "ItemSeed");
            int players = ParseInt(PlayersTextBox.Text, "人数");
            int teamSize = ParseInt(TeamSizeTextBox.Text, "最大队伍人数");
            AnalysisResult result = _analyzer.Analyze(map, seed, players, teamSize, BossCheckBox.IsChecked == true);
            _lastResult = result;
            PreviewGrid.ItemsSource = result.Preview.Select(row => new DisplayPreviewRow
            {
                Stage = row.Stage,
                SceneId = row.SceneId,
                Name = row.SceneId == 0 ? row.Name : MapRuleAnalyzer.SceneName(row.SceneId),
                Quantity = row.Quantity,
                Note = row.Note
            }).ToList();
            PreviewSummaryText.Text = $"容量 {result.Capacity}；墙内抽取 {result.Sampled.Sum(item => item.Quantity)}；策略后 {result.Processed.Sum(item => item.Quantity)}；目标道具 {result.Objective.Sum(item => item.Quantity)}；最终 {result.Final.Sum(item => item.Quantity)}。BossActive={result.BossActive}。";
            StatusText.Text = "分析完成。";
            await RenderLastPreviewAsync();
        }
        catch (Exception ex)
        {
            ShowError(ex);
        }
    }

    private async void RefreshPreviewClick(object sender, RoutedEventArgs e)
    {
        await RenderLastPreviewAsync();
    }

    private async Task RenderLastPreviewAsync()
    {
        if (_analyzer is null || _lastResult is null)
        {
            ClearMapPreview("请先分析当前地图。");
            return;
        }

        _previewCts?.Cancel();
        using var cts = new CancellationTokenSource();
        _previewCts = cts;
        MapPreviewSummaryText.Text = "正在按客户端资源渲染地图，并放置本次道具结果…";
        try
        {
            string clientRoot = _analyzer.ClientRoot;
            MapPreviewRenderResult rendered = await Task.Run(
                () => MapPreviewRenderer.Render(clientRoot, _lastResult.Map, _lastResult, cts.Token),
                cts.Token);
            cts.Token.ThrowIfCancellationRequested();
            ShowMapPreview(rendered);
            StatusText.Text = "分析和地图预览完成。";
        }
        catch (OperationCanceledException)
        {
        }
        catch (Exception ex)
        {
            ClearMapPreview("地图渲染失败：" + ex.Message);
            StatusText.Text = "分析完成，但地图预览失败。";
        }
        finally
        {
            if (ReferenceEquals(_previewCts, cts))
            {
                _previewCts = null;
            }
        }
    }

    private void ShowMapPreview(MapPreviewRenderResult rendered)
    {
        MapPreviewCanvas.Children.Clear();
        MapPreviewCanvas.Width = rendered.Width;
        MapPreviewCanvas.Height = rendered.Height;

        var image = new WpfImage
        {
            Source = rendered.Image,
            Width = rendered.Width,
            Height = rendered.Height,
            Stretch = Stretch.None,
            IsHitTestVisible = false
        };
        MapPreviewCanvas.Children.Add(image);

        foreach (MapPreviewOverlay overlay in rendered.Overlays)
        {
            var badge = new Border
            {
                Width = 38,
                Height = 22,
                Padding = new Thickness(1),
                CornerRadius = new CornerRadius(3),
                BorderThickness = new Thickness(1),
                BorderBrush = WpfBrushes.White,
                Background = OverlayBackground(overlay),
                ToolTip = overlay.Tooltip,
                Child = new TextBlock
                {
                    Text = overlay.Kind == "玩法目标"
                        ? $"{overlay.Label}×{overlay.Quantity}"
                        : overlay.Label,
                    Foreground = WpfBrushes.White,
                    FontSize = 10,
                    FontWeight = FontWeights.Bold,
                    HorizontalAlignment = System.Windows.HorizontalAlignment.Center,
                    VerticalAlignment = System.Windows.VerticalAlignment.Center,
                    TextAlignment = TextAlignment.Center,
                    TextTrimming = TextTrimming.CharacterEllipsis
                }
            };
            Canvas.SetLeft(badge, Math.Max(0, overlay.X + 1));
            Canvas.SetTop(badge, Math.Max(0, overlay.Y + 1));
            MapPreviewCanvas.Children.Add(badge);
        }

        MapPreviewZoomSlider.Value = 1;
        MapPreviewCanvas.LayoutTransform = new ScaleTransform(1, 1);
        MapPreviewSummaryText.Text = $"{rendered.ResourceText} 已叠加 {rendered.Overlays.Count} 个位置标记。墙内标记按 ItemSeed 使用客户端坐标洗牌；鼠标悬停可查看 Scene ID、名称和数量。";
    }

    private void ClearMapPreview(string message)
    {
        MapPreviewCanvas.Children.Clear();
        MapPreviewCanvas.Width = 0;
        MapPreviewCanvas.Height = 0;
        MapPreviewSummaryText.Text = message;
    }

    private void MapPreviewZoomChanged(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (MapPreviewCanvas is null) return;
        MapPreviewCanvas.LayoutTransform = new ScaleTransform(e.NewValue, e.NewValue);
    }

    private static WpfBrush OverlayBackground(MapPreviewOverlay overlay)
    {
        if (overlay.Kind == "玩法目标") return new SolidColorBrush(WpfColor.FromArgb(220, 178, 116, 0));
        if (overlay.SceneId is >= 1 and <= 3) return new SolidColorBrush(WpfColor.FromArgb(220, 36, 125, 66));
        if (overlay.SceneId is >= 6 and <= 8) return new SolidColorBrush(WpfColor.FromArgb(220, 98, 60, 146));
        return new SolidColorBrush(WpfColor.FromArgb(220, 20, 88, 150));
    }

    private void ExportJsonClick(object sender, RoutedEventArgs e)
    {
        if (_lastResult is null)
        {
            WpfMessageBox.Show(this, "请先分析一张地图。", "没有可导出的结果", MessageBoxButton.OK, MessageBoxImage.Information);
            return;
        }
        var dialog = new Microsoft.Win32.SaveFileDialog
        {
            Title = "导出地图道具规则 JSON",
            Filter = "JSON 文件 (*.json)|*.json|所有文件 (*.*)|*.*",
            FileName = $"map-{_lastResult.Map.Id}-wall-items.json",
            AddExtension = true,
            OverwritePrompt = true
        };
        if (dialog.ShowDialog(this) != true) return;
        try
        {
            File.WriteAllText(dialog.FileName, MapRuleAnalyzer.ToJson(_lastResult), new UTF8Encoding(false));
            StatusText.Text = $"已导出：{dialog.FileName}";
        }
        catch (Exception ex)
        {
            ShowError(ex);
        }
    }

    private void UpdateTables(MapEntry map)
    {
        NativeGrid.ItemsSource = map.NativeRules.Select(ToDisplayRule).ToList();
        OverrideGrid.ItemsSource = new ObservableCollection<AppliedOverrideRow>(map.AppliedOverrideDetails);
        ResolvedGrid.ItemsSource = map.ResolvedRules.Select((rule, index) => new DisplayRuleRow
        {
            Index = index,
            SceneId = rule.SceneId,
            Name = MapRuleAnalyzer.SceneName(rule.SceneId),
            Minimum = rule.Minimum,
            Maximum = rule.Maximum,
            ProbabilityText = rule.Probability.ToString("0.########", CultureInfo.InvariantCulture),
            ChanceText = rule.ChancePercent.HasValue ? rule.ChancePercent.Value + "%" : "（原生）",
            Origin = rule.Origin,
            OverrideId = rule.OverrideId ?? ""
        }).ToList();
    }

    private void UpdateMapInfo(MapEntry map)
    {
        string overrides = map.AppliedOverrides.Count == 0 ? "无" : string.Join(", ", map.AppliedOverrides);
        MapInfoText.Text = string.Join(Environment.NewLine,
            $"地图 ID       : {map.Id}",
            $"名称          : {map.Name}",
            $"Family        : {map.Family}",
            $"文件          : {map.FileName}",
            $"原生规则      : {map.NativeRule} ({map.RuleName})",
            $"最大人数      : {map.PlayerLimit}",
            $"道具场字段    : {map.RequiredItemField}",
            $"原始规则数    : {map.NativeRules.Count}（仅参考）",
            $"JSON规则数    : {map.ResolvedRules.Count}",
            $"隐藏埋点容量  : {map.Data.HiddenItemCells.Points.Count}",
            $"目标格数量    : {map.Data.ObjectiveCells.Points.Count}",
            $"流水线策略    : {map.Profile}",
            $"已应用JSON规则: {overrides}");
    }

    private static DisplayRuleRow ToDisplayRule(WallRule rule) => new()
    {
        Index = rule.Index,
        SceneId = rule.SceneId,
        Name = MapRuleAnalyzer.SceneName(rule.SceneId),
        Minimum = rule.Minimum,
        Maximum = rule.Maximum,
        ProbabilityText = rule.Probability.ToString("0.########", CultureInfo.InvariantCulture),
        ChanceText = "（原生）"
    };

    private static string FindDefaultClientRoot()
    {
        string profile = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        string[] knownLocations =
        [
            Path.Combine(profile, "source", "repos", "qqtang-dev", "client", "original"),
            Path.Combine(profile, "source", "repos", "qqtang", "client", "original")
        ];
        string? known = knownLocations.FirstOrDefault(path => File.Exists(Path.Combine(path, "map", "mapDesc.py")));
        if (known is not null) return known;

        string? current = AppContext.BaseDirectory;
        for (int index = 0; index < 6 && current is not null; index++)
        {
            string candidate = Path.Combine(current, "client", "original");
            if (File.Exists(Path.Combine(candidate, "Client.exe"))) return candidate;
            current = Directory.GetParent(current)?.FullName;
        }
        return "";
    }

    private static uint ParseUInt(string text, string name)
    {
        if (!uint.TryParse(text, NumberStyles.Integer, CultureInfo.InvariantCulture, out uint value) || value == 0) throw new InvalidDataException($"{name} 必须是大于 0 的整数。 ");
        return value;
    }

    private static int ParseInt(string text, string name)
    {
        if (!int.TryParse(text, NumberStyles.Integer, CultureInfo.InvariantCulture, out int value) || value < 1) throw new InvalidDataException($"{name} 必须是正整数。 ");
        return value;
    }

    private void SetBusy(bool busy, string status)
    {
        LoadButton.IsEnabled = !busy;
        StatusText.Text = status;
        Cursor = busy ? System.Windows.Input.Cursors.Wait : System.Windows.Input.Cursors.Arrow;
    }

    private void ShowError(Exception ex)
    {
        string message = ex is AggregateException aggregate ? aggregate.GetBaseException().Message : ex.Message;
        WpfMessageBox.Show(this, message, "操作失败", MessageBoxButton.OK, MessageBoxImage.Error);
        StatusText.Text = "操作失败。";
    }

    protected override void OnClosed(EventArgs e)
    {
        _previewCts?.Cancel();
        _previewCts?.Dispose();
        base.OnClosed(e);
    }
}
