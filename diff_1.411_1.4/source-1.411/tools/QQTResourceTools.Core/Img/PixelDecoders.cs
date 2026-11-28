namespace QQTResourceTools.Core.Img;

public static class PixelDecoders
{
    public const uint ModeEmpty = 0;
    public const uint ModeRgb565WithAlphaEnd = 3;
    public const uint ModeRgb565WithAlphaEndAlt = 285212672;
    public const uint ModeBgra32 = 8;
    public const uint ModeBgr24 = 16;

    public static byte[] DecodeToRgba(uint width, uint height, uint mode, ReadOnlySpan<byte> originalData)
    {
        return mode switch
        {
            ModeRgb565WithAlphaEnd or ModeRgb565WithAlphaEndAlt => DecodeRgb565WithAlphaAtEnd(width, height, originalData),
            ModeBgra32 => DecodeBgra32ToRgba(width, height, originalData),
            ModeBgr24 => DecodeBgr24ToRgba(width, height, originalData),
            _ => throw new InvalidDataException($"Unsupported IMG mode: {mode}."),
        };
    }

    public static byte[] DecodeRgb565WithAlphaAtEnd(uint width, uint height, ReadOnlySpan<byte> originalData)
    {
        int w = checked((int)width);
        int h = checked((int)height);
        int pixelCount = checked(w * h);

        int rgb565Bytes = checked(pixelCount * 2);
        int expected = checked(rgb565Bytes + pixelCount);
        if (originalData.Length != expected)
        {
            throw new InvalidDataException($"Unexpected RGB565+Alpha data length. Expected {expected}, got {originalData.Length}.");
        }

        byte[] rgba = new byte[checked(pixelCount * 4)];

        for (int pixelIndex = 0; pixelIndex < pixelCount; pixelIndex++)
        {
            int src565 = pixelIndex * 2;
            byte low = originalData[src565];
            byte high = originalData[src565 + 1];

            int r = ((high & 0b1111_1000) >> 3) * 255 / 31;
            int g = (((high & 0b0000_0111) << 3) | ((low & 0b1110_0000) >> 5)) * 255 / 63;
            int b = (low & 0b0001_1111) * 255 / 31;

            byte alphaByte = originalData[rgb565Bytes + pixelIndex];
            int a = alphaByte * 255 / 32;

            int dst = pixelIndex * 4;
            rgba[dst] = (byte)r;
            rgba[dst + 1] = (byte)g;
            rgba[dst + 2] = (byte)b;
            rgba[dst + 3] = (byte)a;
        }

        return rgba;
    }

    public static byte[] DecodeBgra32ToRgba(uint width, uint height, ReadOnlySpan<byte> originalData)
    {
        int w = checked((int)width);
        int h = checked((int)height);
        int pixelCount = checked(w * h);
        int expected = checked(pixelCount * 4);
        if (originalData.Length != expected)
        {
            throw new InvalidDataException($"Unexpected BGRA32 data length. Expected {expected}, got {originalData.Length}.");
        }

        byte[] rgba = new byte[expected];
        for (int pixelIndex = 0; pixelIndex < pixelCount; pixelIndex++)
        {
            int src = pixelIndex * 4;
            int dst = src;
            rgba[dst] = originalData[src + 2]; // R
            rgba[dst + 1] = originalData[src + 1]; // G
            rgba[dst + 2] = originalData[src]; // B
            rgba[dst + 3] = originalData[src + 3]; // A
        }

        return rgba;
    }

    public static byte[] DecodeBgr24ToRgba(uint width, uint height, ReadOnlySpan<byte> originalData)
    {
        int w = checked((int)width);
        int h = checked((int)height);
        int pixelCount = checked(w * h);
        int expected = checked(pixelCount * 3);
        if (originalData.Length != expected)
        {
            throw new InvalidDataException($"Unexpected BGR24 data length. Expected {expected}, got {originalData.Length}.");
        }

        byte[] rgba = new byte[checked(pixelCount * 4)];
        for (int pixelIndex = 0; pixelIndex < pixelCount; pixelIndex++)
        {
            int src = pixelIndex * 3;
            int dst = pixelIndex * 4;
            rgba[dst] = originalData[src + 2]; // R
            rgba[dst + 1] = originalData[src + 1]; // G
            rgba[dst + 2] = originalData[src]; // B
            rgba[dst + 3] = 255;
        }

        return rgba;
    }
}

