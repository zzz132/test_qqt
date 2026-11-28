using SixLabors.ImageSharp;
using SixLabors.ImageSharp.Formats.Gif;
using SixLabors.ImageSharp.PixelFormats;

namespace QQTResourceTools.Core.Img;

public static class ImgGifExporter
{
    private const byte GifAlphaThreshold = 128;
    public static void ExportFileToGifSeries(
        string imgFilePath,
        string outputPathPrefix,
        int frameDelayMs,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(imgFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputPathPrefix);

        using FileStream stream = File.OpenRead(imgFilePath);
        ExportToGifSeries(stream, outputPathPrefix, frameDelayMs, cancellationToken);
    }

    public static void ExportToGifSeries(
        Stream imgStream,
        string outputPathPrefix,
        int frameDelayMs,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(imgStream);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputPathPrefix);

        if (!imgStream.CanRead)
        {
            throw new ArgumentException("IMG stream must be readable.", nameof(imgStream));
        }

        long startPosition = imgStream.CanSeek ? imgStream.Position : 0;

        SpriteHeader header;
        try
        {
            using var headerReader = new BinaryReader(imgStream, System.Text.Encoding.UTF8, leaveOpen: true);
            header = SpriteHeader.ReadFrom(headerReader);
        }
        catch (InvalidDataException)
        {
            if (imgStream.CanSeek)
            {
                imgStream.Seek(startPosition, SeekOrigin.Begin);
            }

            if (TryExportStandardImageToSingleGif(imgStream, outputPathPrefix, frameDelayMs, cancellationToken))
            {
                return;
            }

            throw;
        }

        if (imgStream.CanSeek)
        {
            imgStream.Seek(startPosition, SeekOrigin.Begin);
        }

        string? outputDir = Path.GetDirectoryName(outputPathPrefix);
        if (!string.IsNullOrWhiteSpace(outputDir))
        {
            Directory.CreateDirectory(outputDir);
        }

        int directions = checked((int)header.Directions);
        for (int direction = 0; direction < directions; direction++)
        {
            cancellationToken.ThrowIfCancellationRequested();

            if (imgStream.CanSeek)
            {
                imgStream.Seek(startPosition, SeekOrigin.Begin);
            }
            else
            {
                throw new ArgumentException("IMG stream must be seekable to export multiple directions.", nameof(imgStream));
            }

            string outputPath = $"{outputPathPrefix}_{direction}.gif";
            ExportDirectionToGif(imgStream, direction, outputPath, frameDelayMs, cancellationToken);
        }
    }

    public static void ExportDirectionToGif(
        Stream imgStream,
        int directionIndex,
        string outputGifPath,
        int frameDelayMs,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(imgStream);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputGifPath);
        ArgumentOutOfRangeException.ThrowIfNegative(directionIndex);

        if (!imgStream.CanRead)
        {
            throw new ArgumentException("IMG stream must be readable.", nameof(imgStream));
        }

        long startPosition = imgStream.CanSeek ? imgStream.Position : 0;

        SpriteHeader header;
        try
        {
            using var headerReader = new BinaryReader(imgStream, System.Text.Encoding.UTF8, leaveOpen: true);
            header = SpriteHeader.ReadFrom(headerReader);
        }
        catch (InvalidDataException)
        {
            if (imgStream.CanSeek)
            {
                imgStream.Seek(startPosition, SeekOrigin.Begin);
            }

            if (TryExportStandardImageToGif(imgStream, outputGifPath, frameDelayMs, cancellationToken))
            {
                return;
            }

            throw;
        }

        if (imgStream.CanSeek)
        {
            imgStream.Seek(startPosition, SeekOrigin.Begin);
        }

        int baseX = NormalizeImgHeaderOffset(header.Unknown1);
        int baseY = NormalizeImgHeaderOffset(header.Unknown2);
        int headerCanvasW = NormalizeImgHeaderCanvasDimension(header.Width);
        int headerCanvasH = NormalizeImgHeaderCanvasDimension(header.Height);

        var decoded = new List<DecodedImgFramePixels>();
        ImgDecoder.DecodeDirectionToRgbaFrames(
            imgStream,
            directionIndex: directionIndex,
            onFrameDecoded: frame =>
            {
                cancellationToken.ThrowIfCancellationRequested();
                decoded.Add(frame);
            },
            strict: false,
            cancellationToken: cancellationToken);

        if (decoded.Count == 0)
        {
            int placeholderW = ClampDimension(headerCanvasW > 0 ? headerCanvasW : 1);
            int placeholderH = ClampDimension(headerCanvasH > 0 ? headerCanvasH : 1);
            using Image<Rgba32> placeholder = new(placeholderW, placeholderH);
            SaveAsGifWithMetadata(placeholder, outputGifPath, frameDelayMs, cancellationToken);
            return;
        }

        ComputeAlignedCanvas(
            decoded,
            baseX,
            baseY,
            headerCanvasW,
            headerCanvasH,
            out int canvasW,
            out int canvasH,
            out int shiftX,
            out int shiftY,
            cancellationToken);

        int frameDelayCentiseconds = ToGifFrameDelayCentiseconds(frameDelayMs);

        byte[] canvas0 = new byte[checked(canvasW * canvasH * 4)];
        DecodedImgFramePixels first = decoded[0];
        BlitRgba(
            canvas0,
            canvasW,
            canvasH,
            first.Rgba32,
            checked((int)first.Width),
            checked((int)first.Height),
            destX: first.Cx - baseX + shiftX,
            destY: first.Cy - baseY + shiftY);
        ApplyAlphaThresholdInPlace(canvas0, threshold: GifAlphaThreshold);

        using Image<Rgba32> gif = Image.LoadPixelData<Rgba32>(canvas0, canvasW, canvasH);
        gif.Metadata.GetGifMetadata().RepeatCount = 0;
        gif.Frames.RootFrame.Metadata.GetGifMetadata().FrameDelay = frameDelayCentiseconds;
        gif.Frames.RootFrame.Metadata.GetGifMetadata().DisposalMethod = GifDisposalMethod.RestoreToBackground;

        for (int i = 1; i < decoded.Count; i++)
        {
            cancellationToken.ThrowIfCancellationRequested();

            DecodedImgFramePixels frame = decoded[i];

            byte[] canvas = new byte[checked(canvasW * canvasH * 4)];
            BlitRgba(
                canvas,
                canvasW,
                canvasH,
                frame.Rgba32,
                checked((int)frame.Width),
                checked((int)frame.Height),
                destX: frame.Cx - baseX + shiftX,
                destY: frame.Cy - baseY + shiftY);
            ApplyAlphaThresholdInPlace(canvas, threshold: GifAlphaThreshold);

            using Image<Rgba32> frameImage = Image.LoadPixelData<Rgba32>(canvas, canvasW, canvasH);
            gif.Frames.AddFrame(frameImage.Frames.RootFrame);
            gif.Frames[^1].Metadata.GetGifMetadata().FrameDelay = frameDelayCentiseconds;
            gif.Frames[^1].Metadata.GetGifMetadata().DisposalMethod = GifDisposalMethod.RestoreToBackground;
        }

        string? outputDir = Path.GetDirectoryName(outputGifPath);
        if (!string.IsNullOrWhiteSpace(outputDir))
        {
            Directory.CreateDirectory(outputDir);
        }

        cancellationToken.ThrowIfCancellationRequested();
        gif.SaveAsGif(outputGifPath, new GifEncoder { ColorTableMode = GifColorTableMode.Global });
    }

    private static bool TryExportStandardImageToSingleGif(
        Stream stream,
        string outputPathPrefix,
        int frameDelayMs,
        CancellationToken cancellationToken)
    {
        try
        {
            cancellationToken.ThrowIfCancellationRequested();

            using Image<Rgba32> image = Image.Load<Rgba32>(stream);
            string outputPath = $"{outputPathPrefix}_0.gif";

            string? outputDir = Path.GetDirectoryName(outputPath);
            if (!string.IsNullOrWhiteSpace(outputDir))
            {
                Directory.CreateDirectory(outputDir);
            }

            SaveAsGifWithMetadata(image, outputPath, frameDelayMs, cancellationToken);
            return true;
        }
        catch
        {
            return false;
        }
    }

    private static bool TryExportStandardImageToGif(
        Stream stream,
        string outputGifPath,
        int frameDelayMs,
        CancellationToken cancellationToken)
    {
        try
        {
            cancellationToken.ThrowIfCancellationRequested();

            using Image<Rgba32> image = Image.Load<Rgba32>(stream);

            string? outputDir = Path.GetDirectoryName(outputGifPath);
            if (!string.IsNullOrWhiteSpace(outputDir))
            {
                Directory.CreateDirectory(outputDir);
            }

            image.Metadata.GetGifMetadata().RepeatCount = 0;
            image.Frames.RootFrame.Metadata.GetGifMetadata().FrameDelay = ToGifFrameDelayCentiseconds(frameDelayMs);
            image.SaveAsGif(outputGifPath, new GifEncoder { ColorTableMode = GifColorTableMode.Global });
            return true;
        }
        catch
        {
            return false;
        }
    }

    private static void SaveAsGifWithMetadata(Image<Rgba32> image, string outputPath, int frameDelayMs, CancellationToken cancellationToken)
    {
        cancellationToken.ThrowIfCancellationRequested();

        image.Metadata.GetGifMetadata().RepeatCount = 0;
        image.Frames.RootFrame.Metadata.GetGifMetadata().FrameDelay = ToGifFrameDelayCentiseconds(frameDelayMs);
        image.SaveAsGif(outputPath, new GifEncoder { ColorTableMode = GifColorTableMode.Global });
    }

    private static int ToGifFrameDelayCentiseconds(int frameDelayMs)
    {
        double cs = frameDelayMs / 10.0;
        int rounded = (int)Math.Round(cs, MidpointRounding.AwayFromZero);
        return Math.Clamp(rounded, 1, 65535);
    }

    private static void ApplyAlphaThresholdInPlace(byte[] rgba, byte threshold)
    {
        for (int i = 0; i + 3 < rgba.Length; i += 4)
        {
            byte a = rgba[i + 3];
            if (a < threshold)
            {
                // Set fully transparent pixels to transparent black (0,0,0,0)
                // This ensures all transparent pixels map to the same palette entry
                rgba[i] = 0;     // R
                rgba[i + 1] = 0; // G
                rgba[i + 2] = 0; // B
                rgba[i + 3] = 0; // A
            }
            else
            {
                rgba[i + 3] = 255;
            }
        }
    }

    private static int NormalizeImgHeaderOffset(uint value)
    {
        int offset = unchecked((int)value);
        if (offset == 0)
        {
            return 0;
        }

        if (Math.Abs((long)offset) > 1_000_000)
        {
            return 0;
        }

        return offset;
    }

    private static int NormalizeImgHeaderCanvasDimension(uint value)
    {
        int dim = unchecked((int)value);
        if (dim <= 0)
        {
            return 0;
        }

        const int MaxDimension = 16384;
        if (dim > MaxDimension)
        {
            return 0;
        }

        return dim;
    }

    private static int ClampDimension(int value)
    {
        if (value <= 0)
        {
            return 1;
        }

        const int MaxDimension = 16384;
        return Math.Min(value, MaxDimension);
    }

    private static void ComputeAlignedCanvas(
        IReadOnlyList<DecodedImgFramePixels> frames,
        int baseX,
        int baseY,
        int headerCanvasW,
        int headerCanvasH,
        out int canvasW,
        out int canvasH,
        out int shiftX,
        out int shiftY,
        CancellationToken cancellationToken)
    {
        int boundsMinX = 0;
        int boundsMinY = 0;
        int boundsMaxX = 0;
        int boundsMaxY = 0;

        bool first = true;
        foreach (DecodedImgFramePixels frame in frames)
        {
            cancellationToken.ThrowIfCancellationRequested();

            int w = checked((int)frame.Width);
            int h = checked((int)frame.Height);
            int x = frame.Cx - baseX;
            int y = frame.Cy - baseY;

            if (first)
            {
                boundsMinX = x;
                boundsMinY = y;
                boundsMaxX = checked(x + w);
                boundsMaxY = checked(y + h);
                first = false;
                continue;
            }

            boundsMinX = Math.Min(boundsMinX, x);
            boundsMinY = Math.Min(boundsMinY, y);
            boundsMaxX = Math.Max(boundsMaxX, checked(x + w));
            boundsMaxY = Math.Max(boundsMaxY, checked(y + h));
        }

        int minX = Math.Min(0, boundsMinX);
        int minY = Math.Min(0, boundsMinY);
        int maxX = boundsMaxX;
        int maxY = boundsMaxY;

        if (headerCanvasW > 0)
        {
            maxX = Math.Max(maxX, headerCanvasW);
        }

        if (headerCanvasH > 0)
        {
            maxY = Math.Max(maxY, headerCanvasH);
        }

        canvasW = ClampDimension(checked(maxX - minX));
        canvasH = ClampDimension(checked(maxY - minY));
        shiftX = -minX;
        shiftY = -minY;
    }

    private static void BlitRgba(byte[] destRgba, int destWidth, int destHeight, byte[] srcRgba, int srcWidth, int srcHeight, int destX, int destY)
    {
        if (destWidth <= 0 || destHeight <= 0 || srcWidth <= 0 || srcHeight <= 0)
        {
            return;
        }

        int x0 = Math.Max(0, destX);
        int y0 = Math.Max(0, destY);
        int x1 = Math.Min(destWidth, destX + srcWidth);
        int y1 = Math.Min(destHeight, destY + srcHeight);

        if (x0 >= x1 || y0 >= y1)
        {
            return;
        }

        int copyWidth = x1 - x0;
        int copyHeight = y1 - y0;

        int srcStartX = x0 - destX;
        int srcStartY = y0 - destY;

        const int BytesPerPixel = 4;
        int srcStride = checked(srcWidth * BytesPerPixel);
        int destStride = checked(destWidth * BytesPerPixel);
        int rowBytes = checked(copyWidth * BytesPerPixel);

        for (int row = 0; row < copyHeight; row++)
        {
            int srcIndex = checked((srcStartY + row) * srcStride + srcStartX * BytesPerPixel);
            int destIndex = checked((y0 + row) * destStride + x0 * BytesPerPixel);
            Buffer.BlockCopy(srcRgba, srcIndex, destRgba, destIndex, rowBytes);
        }
    }
}
