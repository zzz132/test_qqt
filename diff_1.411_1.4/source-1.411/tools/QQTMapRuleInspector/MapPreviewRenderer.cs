using System.Globalization;
using System.IO;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using QQTResourceTools.Core.Img;
using QQTResourceTools.Core.Map;
using SixLabors.ImageSharp;
using SixLabors.ImageSharp.PixelFormats;

namespace QQTMapRuleInspector;

/// <summary>
/// Renders the copied QQTResourceTools map renderer and places the selected
/// wall-item result on the exact hidden-item coordinate list from the .map.
/// </summary>
public static class MapPreviewRenderer
{
    public static MapPreviewRenderResult Render(
        string clientRoot,
        MapEntry map,
        AnalysisResult analysis,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(clientRoot);
        ArgumentNullException.ThrowIfNull(map);
        ArgumentNullException.ThrowIfNull(analysis);
        cancellationToken.ThrowIfCancellationRequested();

        using var resolver = MapResourceResolver.CreateForResourceRoot(clientRoot);
        IReadOnlyDictionary<int, MapElemPropEntry> elementProperties = resolver.LoadMapElemProps(cancellationToken);
        var tileCache = new Dictionary<string, Image<Rgba32>>(StringComparer.OrdinalIgnoreCase);

        try
        {
            Image<Rgba32>? LoadTileImage(string virtualPath)
            {
                cancellationToken.ThrowIfCancellationRequested();
                string key = NormalizeVirtualPath(virtualPath);
                if (tileCache.TryGetValue(key, out Image<Rgba32>? cached))
                {
                    return cached;
                }

                if (!resolver.TryReadVirtualFileBytes(virtualPath, cancellationToken, out byte[] bytes))
                {
                    return null;
                }

                using var stream = new MemoryStream(bytes, writable: false);
                Image<Rgba32>? decoded = ImgDecoder.TryDecodeFirstFrameToImage(stream, directionIndex: 0, cancellationToken: cancellationToken);
                if (decoded is null)
                {
                    return null;
                }

                tileCache[key] = decoded;
                return decoded;
            }

            MapRenderResult rendered = MapRenderer.RenderToImageWithBounds(map.Data, elementProperties, LoadTileImage);
            using Image<Rgba32> image = rendered.Image;
            BitmapSource bitmap = CreateBitmapSource(image);
            IReadOnlyList<MapPreviewOverlay> overlays = BuildOverlays(map, analysis, rendered.OriginX, rendered.OriginY);
            string resourceText = $"资源已加载；地图画布 {image.Width} × {image.Height}；墙内埋点 {map.Data.HiddenItemCells.Points.Count} 个。";
            return new MapPreviewRenderResult(bitmap, image.Width, image.Height, overlays, resourceText);
        }
        finally
        {
            foreach (Image<Rgba32> image in tileCache.Values)
            {
                image.Dispose();
            }
        }
    }

    private static IReadOnlyList<MapPreviewOverlay> BuildOverlays(
        MapEntry map,
        AnalysisResult analysis,
        int originX,
        int originY)
    {
        var hiddenPoints = map.Data.HiddenItemCells.Points
            .Select(point => new PreviewPoint(point.X, point.Y))
            .ToList();
        NativeShuffle(hiddenPoints, analysis.ItemSeed);

        var overlays = new List<MapPreviewOverlay>();
        int coordinateIndex = 0;
        foreach (ItemQuantity item in analysis.Processed)
        {
            for (int quantityIndex = 0; quantityIndex < item.Quantity && coordinateIndex < hiddenPoints.Count; quantityIndex++)
            {
                PreviewPoint point = hiddenPoints[coordinateIndex++];
                overlays.Add(CreateOverlay(
                    point,
                    originX,
                    originY,
                    item.SceneId,
                    "墙内道具",
                    1,
                    $"墙内道具：Scene {item.SceneId} {MapRuleAnalyzer.SceneName(item.SceneId)}"));
            }

            if (coordinateIndex == hiddenPoints.Count)
            {
                break;
            }
        }

        IReadOnlyList<MapPoint> objectivePoints = map.Data.ObjectiveCells.Points;
        for (int index = 0; index < analysis.Objective.Count; index++)
        {
            if (objectivePoints.Count == 0)
            {
                break;
            }

            MapPoint point = objectivePoints[index % objectivePoints.Count];
            ItemQuantity item = analysis.Objective[index];
            overlays.Add(CreateOverlay(
                new PreviewPoint(point.X, point.Y),
                originX,
                originY,
                item.SceneId,
                "玩法目标",
                item.Quantity,
                $"玩法目标：Scene {item.SceneId} {MapRuleAnalyzer.SceneName(item.SceneId)}，数量 {item.Quantity}"));
        }

        return overlays;
    }

    private static MapPreviewOverlay CreateOverlay(
        PreviewPoint point,
        int originX,
        int originY,
        uint sceneId,
        string kind,
        int quantity,
        string tooltip)
    {
        int x = checked(point.X * MapRenderer.TileSize - originX);
        int y = checked(point.Y * MapRenderer.TileSize - originY);
        return new MapPreviewOverlay(
            x,
            y,
            sceneId,
            MapRuleAnalyzer.SceneName(sceneId),
            kind,
            quantity,
            sceneId.ToString(CultureInfo.InvariantCulture),
            tooltip);
    }

    private static void NativeShuffle(List<PreviewPoint> points, uint itemSeed)
    {
        if (points.Count == 0)
        {
            return;
        }

        var random = new NativeMapRandom(itemSeed);
        uint count = checked((uint)points.Count);
        for (int index = 0; index < points.Count; index++)
        {
            int first = checked((int)(random.Next() % count));
            int second = checked((int)(random.Next() % count));
            (points[first], points[second]) = (points[second], points[first]);
        }
    }

    private static BitmapSource CreateBitmapSource(Image<Rgba32> image)
    {
        int width = image.Width;
        int height = image.Height;
        byte[] pixels = new byte[checked(width * height * 4)];
        image.CopyPixelDataTo(pixels);
        for (int index = 0; index < pixels.Length; index += 4)
        {
            (pixels[index], pixels[index + 2]) = (pixels[index + 2], pixels[index]);
        }

        var bitmap = BitmapSource.Create(
            width,
            height,
            96,
            96,
            PixelFormats.Bgra32,
            null,
            pixels,
            checked(width * 4));
        bitmap.Freeze();
        return bitmap;
    }

    private static string NormalizeVirtualPath(string path) => path.Replace('\\', '/');

    private readonly record struct PreviewPoint(int X, int Y);

    private sealed class NativeMapRandom
    {
        private uint _state;

        public NativeMapRandom(uint seed)
        {
            _state = seed;
        }

        public uint Next()
        {
            unchecked
            {
                uint first = _state * 0x41C64E6D + 0x3039;
                uint second = first * 0x41C64E6D + 0x3039;
                uint third = second * 0x41C64E6D + 0x3039;
                _state = third;
                return ((((first >> 16) % 0x800) << 10) ^ ((second >> 16) % 0x400)) << 10 ^ ((third >> 16) % 0x400);
            }
        }
    }
}

public sealed record MapPreviewRenderResult(
    BitmapSource Image,
    int Width,
    int Height,
    IReadOnlyList<MapPreviewOverlay> Overlays,
    string ResourceText);

public sealed record MapPreviewOverlay(
    int X,
    int Y,
    uint SceneId,
    string Name,
    string Kind,
    int Quantity,
    string Label,
    string Tooltip);
