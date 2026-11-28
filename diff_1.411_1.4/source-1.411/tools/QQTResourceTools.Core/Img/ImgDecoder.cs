using System.Buffers;
using SixLabors.ImageSharp;
using SixLabors.ImageSharp.PixelFormats;

namespace QQTResourceTools.Core.Img;

public static class ImgDecoder
{
    public static void ExportFileToGifSeries(
        string imgFilePath,
        string outputPathPrefix,
        int frameDelayMs,
        CancellationToken cancellationToken = default)
    {
        ImgGifExporter.ExportFileToGifSeries(imgFilePath, outputPathPrefix, frameDelayMs, cancellationToken);
    }

    public static void ExportToGifSeries(
        Stream imgStream,
        string outputPathPrefix,
        int frameDelayMs,
        CancellationToken cancellationToken = default)
    {
        ImgGifExporter.ExportToGifSeries(imgStream, outputPathPrefix, frameDelayMs, cancellationToken);
    }

    public static void DecodeFileToPngSeries(string imgFilePath, string outputPathPrefix, bool strict = false)
    {
        DecodeFileToPngSeries(imgFilePath, outputPathPrefix, strict, onFrameDecoded: null, cancellationToken: default);
    }

    public static void DecodeFileToPngSeries(
        string imgFilePath,
        string outputPathPrefix,
        bool strict,
        Action<DecodedImgFrame>? onFrameDecoded,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(imgFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputPathPrefix);

        using FileStream stream = File.OpenRead(imgFilePath);
        DecodeToPngSeries(stream, outputPathPrefix, strict, onFrameDecoded, cancellationToken);
    }

    public static void DecodeToPngSeries(Stream imgStream, string outputPathPrefix, bool strict = false)
    {
        DecodeToPngSeries(imgStream, outputPathPrefix, strict, onFrameDecoded: null, cancellationToken: default);
    }

    public static void DecodeToPngSeries(
        Stream imgStream,
        string outputPathPrefix,
        bool strict,
        Action<DecodedImgFrame>? onFrameDecoded,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(imgStream);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputPathPrefix);

        long startPosition = imgStream.CanSeek ? imgStream.Position : 0;

        using var reader = new BinaryReader(imgStream, System.Text.Encoding.UTF8, leaveOpen: true);
        SpriteHeader header;
        try
        {
            header = SpriteHeader.ReadFrom(reader);
        }
        catch (InvalidDataException)
        {
            if (imgStream.CanSeek)
            {
                imgStream.Seek(startPosition, SeekOrigin.Begin);
                if (TryDecodeStandardImageToSinglePng(imgStream, outputPathPrefix, onFrameDecoded, cancellationToken))
                {
                    return;
                }
            }

            throw;
        }

        int framesPerDirection = header.FramesPerDirection;
        int directions = checked((int)header.Directions);

        string? outputDir = Path.GetDirectoryName(outputPathPrefix);
        if (!string.IsNullOrWhiteSpace(outputDir))
        {
            Directory.CreateDirectory(outputDir);
        }

        bool wroteAny = false;
        for (int direction = 0; direction < directions; direction++)
        {
            for (int frame = 0; frame < framesPerDirection; frame++)
            {
                cancellationToken.ThrowIfCancellationRequested();

                FrameMetadata frameMetadata = FrameMetadata.ReadFrom(reader);

                if (frameMetadata.Mode == PixelDecoders.ModeEmpty)
                {
                    continue;
                }

                ImageMetadata imageMetadata = ImageMetadata.ReadFrom(reader);
                int w = checked((int)imageMetadata.Width);
                int h = checked((int)imageMetadata.Height);

                int originalDataSize = frameMetadata.Mode switch
                {
                    PixelDecoders.ModeRgb565WithAlphaEnd or PixelDecoders.ModeRgb565WithAlphaEndAlt => checked(w * h * 3),
                    PixelDecoders.ModeBgra32 => checked(w * h * 4),
                    PixelDecoders.ModeBgr24 => checked(w * h * 3),
                    _ => throw new InvalidDataException($"Unsupported IMG mode: {frameMetadata.Mode}."),
                };

                byte[] original = reader.ReadBytes(originalDataSize);
                if (original.Length != originalDataSize)
                {
                    throw new EndOfStreamException("Unexpected end of IMG while reading image data.");
                }

                byte[] rgba = PixelDecoders.DecodeToRgba(imageMetadata.Width, imageMetadata.Height, frameMetadata.Mode, original);

                using Image<Rgba32> image = Image.LoadPixelData<Rgba32>(rgba, w, h);
                string outputPath = $"{outputPathPrefix}_{direction}_{frame}.png";
                image.SaveAsPng(outputPath);
                wroteAny = true;

                onFrameDecoded?.Invoke(new DecodedImgFrame(direction, frame, frameMetadata.Mode, imageMetadata.Width, imageMetadata.Height, outputPath));
            }
        }

        // Some sprite containers can contain only empty frames. In that case, export a single transparent placeholder PNG.
        if (!wroteAny)
        {
            int placeholderW = ClampDimension(header.Width);
            int placeholderH = ClampDimension(header.Height);
            using Image<Rgba32> placeholder = new(placeholderW, placeholderH);
            string outputPath = $"{outputPathPrefix}_0_0.png";
            placeholder.SaveAsPng(outputPath);
            onFrameDecoded?.Invoke(new DecodedImgFrame(0, 0, PixelDecoders.ModeEmpty, (uint)placeholderW, (uint)placeholderH, outputPath));
        }

        if (strict && imgStream.CanSeek && imgStream.Position != imgStream.Length)
        {
            throw new InvalidDataException($"IMG decode did not consume the full stream. Remaining bytes: {imgStream.Length - imgStream.Position}.");
        }
    }

    public static void DecodeFileDirectionToRgbaFrames(
        string imgFilePath,
        int directionIndex,
        Action<DecodedImgFramePixels> onFrameDecoded,
        bool strict = false,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(imgFilePath);

        using FileStream stream = File.OpenRead(imgFilePath);
        DecodeDirectionToRgbaFrames(stream, directionIndex, onFrameDecoded, strict, cancellationToken);
    }

    public static void DecodeDirectionToRgbaFrames(
        Stream imgStream,
        int directionIndex,
        Action<DecodedImgFramePixels> onFrameDecoded,
        bool strict = false,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(imgStream);
        ArgumentNullException.ThrowIfNull(onFrameDecoded);
        ArgumentOutOfRangeException.ThrowIfNegative(directionIndex);

        using var reader = new BinaryReader(imgStream, System.Text.Encoding.UTF8, leaveOpen: true);
        SpriteHeader header = SpriteHeader.ReadFrom(reader);

        int framesPerDirection = header.FramesPerDirection;
        int directions = checked((int)header.Directions);
        if (directionIndex >= directions)
        {
            throw new ArgumentOutOfRangeException(nameof(directionIndex), directionIndex, $"Direction index must be < {directions}.");
        }

        for (int direction = 0; direction < directions; direction++)
        {
            for (int frame = 0; frame < framesPerDirection; frame++)
            {
                cancellationToken.ThrowIfCancellationRequested();

                FrameMetadata frameMetadata = FrameMetadata.ReadFrom(reader);
                if (frameMetadata.Mode == PixelDecoders.ModeEmpty)
                {
                    continue;
                }

                ImageMetadata imageMetadata = ImageMetadata.ReadFrom(reader);
                int w = checked((int)imageMetadata.Width);
                int h = checked((int)imageMetadata.Height);

                int originalDataSize = frameMetadata.Mode switch
                {
                    PixelDecoders.ModeRgb565WithAlphaEnd or PixelDecoders.ModeRgb565WithAlphaEndAlt => checked(w * h * 3),
                    PixelDecoders.ModeBgra32 => checked(w * h * 4),
                    PixelDecoders.ModeBgr24 => checked(w * h * 3),
                    _ => throw new InvalidDataException($"Unsupported IMG mode: {frameMetadata.Mode}."),
                };

                if (direction != directionIndex)
                {
                    SkipBytes(reader, originalDataSize);
                    continue;
                }

                byte[] original = reader.ReadBytes(originalDataSize);
                if (original.Length != originalDataSize)
                {
                    throw new EndOfStreamException("Unexpected end of IMG while reading image data.");
                }

                byte[] rgba = PixelDecoders.DecodeToRgba(imageMetadata.Width, imageMetadata.Height, frameMetadata.Mode, original);
                onFrameDecoded(
                    new DecodedImgFramePixels(direction, frame, frameMetadata.Cx, frameMetadata.Cy, frameMetadata.Mode, imageMetadata.Width, imageMetadata.Height, rgba));
            }

            if (!strict && direction == directionIndex)
            {
                return;
            }
        }

        if (strict && imgStream.CanSeek && imgStream.Position != imgStream.Length)
        {
            throw new InvalidDataException($"IMG decode did not consume the full stream. Remaining bytes: {imgStream.Length - imgStream.Position}.");
        }
    }

    public static Image<Rgba32>? TryDecodeFirstFrameToImage(
        Stream imgStream,
        int directionIndex = 0,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(imgStream);
        ArgumentOutOfRangeException.ThrowIfNegative(directionIndex);

        if (!imgStream.CanRead)
        {
            throw new ArgumentException("IMG stream must be readable.", nameof(imgStream));
        }

        long startPosition = imgStream.CanSeek ? imgStream.Position : 0;
        long headerStartPosition = startPosition;
        SpriteHeader header;
        try
        {
            using var headerReader = new BinaryReader(imgStream, System.Text.Encoding.UTF8, leaveOpen: true);
            header = SpriteHeader.ReadFrom(headerReader);
            headerStartPosition = imgStream.CanSeek ? imgStream.Position - 40 : startPosition;
        }
        catch (InvalidDataException)
        {
            if (imgStream.CanSeek)
            {
                imgStream.Seek(startPosition, SeekOrigin.Begin);
            }

            try
            {
                cancellationToken.ThrowIfCancellationRequested();
                return Image.Load<Rgba32>(imgStream);
            }
            catch
            {
                return null;
            }
        }

        if (imgStream.CanSeek)
        {
            imgStream.Seek(headerStartPosition, SeekOrigin.Begin);
        }

        DecodedImgFramePixels? first = null;
        using var cts = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);

        try
        {
            DecodeDirectionToRgbaFrames(
                imgStream,
                directionIndex,
                onFrameDecoded: frame =>
                {
                    if (first is not null)
                    {
                        return;
                    }

                    first = frame;
                    cts.Cancel();
                },
                strict: false,
                cancellationToken: cts.Token);
        }
        catch (OperationCanceledException) when (first is not null)
        {
            // Stopped after the first frame.
        }
        catch (InvalidDataException)
        {
            return null;
        }
        catch (EndOfStreamException)
        {
            return null;
        }

        if (first is null)
        {
            int placeholderW = ClampDimension(header.Width);
            int placeholderH = ClampDimension(header.Height);
            return new Image<Rgba32>(placeholderW, placeholderH);
        }

        int w = checked((int)first.Value.Width);
        int h = checked((int)first.Value.Height);
        return Image.LoadPixelData<Rgba32>(first.Value.Rgba32, w, h);
    }

    private static int ClampDimension(uint value)
    {
        int dim = unchecked((int)value);
        if (dim <= 0)
        {
            return 1;
        }

        const int MaxDimension = 16384;
        return Math.Min(dim, MaxDimension);
    }

    private static void SkipBytes(BinaryReader reader, int byteCount)
    {
        if (byteCount <= 0)
        {
            return;
        }

        Stream stream = reader.BaseStream;
        if (stream.CanSeek)
        {
            stream.Seek(byteCount, SeekOrigin.Current);
            return;
        }

        byte[] buffer = ArrayPool<byte>.Shared.Rent(Math.Min(byteCount, 64 * 1024));
        try
        {
            int remaining = byteCount;
            while (remaining > 0)
            {
                int toRead = Math.Min(remaining, buffer.Length);
                int read = stream.Read(buffer, 0, toRead);
                if (read == 0)
                {
                    throw new EndOfStreamException("Unexpected end of IMG while skipping image data.");
                }

                remaining -= read;
            }
        }
        finally
        {
            ArrayPool<byte>.Shared.Return(buffer);
        }
    }

    private static bool TryDecodeStandardImageToSinglePng(
        Stream imgStream,
        string outputPathPrefix,
        Action<DecodedImgFrame>? onFrameDecoded,
        CancellationToken cancellationToken)
    {
        try
        {
            cancellationToken.ThrowIfCancellationRequested();

            using Image<Rgba32> image = Image.Load<Rgba32>(imgStream);

            string? outputDir = Path.GetDirectoryName(outputPathPrefix);
            if (!string.IsNullOrWhiteSpace(outputDir))
            {
                Directory.CreateDirectory(outputDir);
            }

            string outputPath = $"{outputPathPrefix}_0_0.png";
            image.SaveAsPng(outputPath);

            onFrameDecoded?.Invoke(
                new DecodedImgFrame(
                    Direction: 0,
                    FrameIndex: 0,
                    Mode: PixelDecoders.ModeBgra32,
                    Width: (uint)image.Width,
                    Height: (uint)image.Height,
                    OutputPath: outputPath));

            return true;
        }
        catch
        {
            return false;
        }
    }
}
