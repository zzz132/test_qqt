using SixLabors.ImageSharp;
using SixLabors.ImageSharp.PixelFormats;
using SixLabors.ImageSharp.Processing;

namespace QQTResourceTools.Core.Map;

public static class MapRenderer
{
    public const int TileSize = 40;
    public const int MinCityId = 1;
    public const int MaxCityId = 19;

    // Keep parity with WPF preview constraints and avoid unbounded allocations.
    private const int MaxCanvasDimension = 16384;

    public static Image<Rgba32> RenderToImage(
        MapData mapData,
        IReadOnlyDictionary<int, MapElemPropEntry> elemProps,
        Func<string, Image<Rgba32>?> loadTileImage)
    {
        return RenderToImageWithBounds(mapData, elemProps, loadTileImage).Image;
    }

    /// <summary>
    /// Renders the map and keeps the source-grid origin used by the returned image.
    /// The origin is needed by overlays because large map elements may extend beyond
    /// the ordinary width * TileSize rectangle.
    /// </summary>
    public static MapRenderResult RenderToImageWithBounds(
        MapData mapData,
        IReadOnlyDictionary<int, MapElemPropEntry> elemProps,
        Func<string, Image<Rgba32>?> loadTileImage)
    {
        ArgumentNullException.ThrowIfNull(mapData);
        ArgumentNullException.ThrowIfNull(elemProps);
        ArgumentNullException.ThrowIfNull(loadTileImage);

        int width = mapData.Header.Width;
        int height = mapData.Header.Height;
        int baseCanvasWidth = checked(width * TileSize);
        int baseCanvasHeight = checked(height * TileSize);

        if (baseCanvasWidth <= 0 || baseCanvasHeight <= 0)
        {
            throw new InvalidDataException($"Invalid map canvas size: {baseCanvasWidth}x{baseCanvasHeight}.");
        }

        // Collect draw calls first to compute the union bounds and avoid clipping elements that overflow the base map rectangle.
        // Java viewer shows those fully; we match that behavior by expanding the canvas.
        var drawCalls = new List<DrawCall>(checked(width * height * 3));
        int minX = 0;
        int minY = 0;
        int maxX = baseCanvasWidth;
        int maxY = baseCanvasHeight;

        void AddDrawCall(Image<Rgba32> tileImage, int x, int y)
        {
            drawCalls.Add(new DrawCall(tileImage, x, y));

            minX = Math.Min(minX, x);
            minY = Math.Min(minY, y);
            maxX = Math.Max(maxX, checked(x + tileImage.Width));
            maxY = Math.Max(maxY, checked(y + tileImage.Height));
        }

        // From bottom layer to top layer: 2 -> 1 -> 0.
        for (int layerIndex = 2; layerIndex >= 0; layerIndex--)
        {
            if (layerIndex < 0 || layerIndex >= mapData.Layers.Count)
            {
                continue;
            }

            MapLayer layer = mapData.Layers[layerIndex];
            for (int y = 0; y < height; y++)
            {
                for (int x = 0; x < width; x++)
                {
                    MapElement element = layer.GetElement(x, y);
                    if (TryBuildDrawCall(element, x, y, elemProps, loadTileImage, out DrawCall drawCall))
                    {
                        AddDrawCall(drawCall.Image, drawCall.X, drawCall.Y);
                    }
                }
            }
        }

        foreach (DrawCall drawCall in EnumerateSpecialDrawCalls(mapData, elemProps, loadTileImage))
        {
            AddDrawCall(drawCall.Image, drawCall.X, drawCall.Y);
        }

        int canvasWidth = checked(maxX - minX);
        int canvasHeight = checked(maxY - minY);

        if (canvasWidth <= 0 || canvasHeight <= 0)
        {
            throw new InvalidDataException($"Invalid map canvas bounds: {canvasWidth}x{canvasHeight}.");
        }

        if (canvasWidth > MaxCanvasDimension || canvasHeight > MaxCanvasDimension)
        {
            throw new InvalidDataException($"Map canvas too large: {canvasWidth}x{canvasHeight}.");
        }

        int shiftX = -minX;
        int shiftY = -minY;

        var canvas = new Image<Rgba32>(canvasWidth, canvasHeight);
        canvas.Mutate(ctx =>
        {
            foreach (DrawCall call in drawCalls)
            {
                ctx.DrawImage(call.Image, new Point(checked(call.X + shiftX), checked(call.Y + shiftY)), 1f);
            }
        });
        return new MapRenderResult(canvas, minX, minY);
    }

    private static IEnumerable<DrawCall> EnumerateSpecialDrawCalls(
        MapData mapData,
        IReadOnlyDictionary<int, MapElemPropEntry> elemProps,
        Func<string, Image<Rgba32>?> loadTileImage)
    {
        IReadOnlyList<int> specialValues = MapGameModes.GetSpecialElementValues(checked((int)mapData.Header.NativeRuleId));
        if (specialValues.Count == 0)
        {
            yield break;
        }

        MapPointGroup group = mapData.ObjectiveCells;
        int count = Math.Min(specialValues.Count, group.Points.Count);
        for (int i = 0; i < count; i++)
        {
            MapPoint point = group.Points[i];
            int x = point.X;
            int y = point.Y;
            if ((uint)x >= (uint)mapData.Header.Width || (uint)y >= (uint)mapData.Header.Height)
            {
                continue;
            }

            if (TryBuildDrawCall(new MapElement(specialValues[i]), x, y, elemProps, loadTileImage, out DrawCall drawCall))
            {
                yield return drawCall;
            }
        }
    }

    private static bool TryBuildDrawCall(
        MapElement element,
        int gridX,
        int gridY,
        IReadOnlyDictionary<int, MapElemPropEntry> elemProps,
        Func<string, Image<Rgba32>?> loadTileImage,
        out DrawCall drawCall)
    {
        drawCall = default;
        if (!MapElementResources.TryGetRelativeImagePath(element, out string imgPath))
        {
            return false;
        }

        Image<Rgba32>? tileImage = loadTileImage(imgPath);
        if (tileImage is null)
        {
            return false;
        }

        int offsetX = 0;
        int offsetY = 0;
        if (elemProps.TryGetValue(element.Value, out MapElemPropEntry prop))
        {
            offsetX = prop.OffsetX;
            offsetY = prop.OffsetY;
        }

        MapOffset extra = MapElementExtraOffsets.Get(element.Value);

        int drawX = checked(gridX * TileSize - offsetX + extra.X);
        int drawY = checked(gridY * TileSize - offsetY + extra.Y);

        drawCall = new DrawCall(tileImage, drawX, drawY);
        return true;
    }

    private readonly record struct DrawCall(Image<Rgba32> Image, int X, int Y);
}

public readonly record struct MapRenderResult(Image<Rgba32> Image, int OriginX, int OriginY);
