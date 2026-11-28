namespace QQTResourceTools.Core.Img;

public readonly record struct SpriteHeader(
    uint VersionId,
    uint FrameInfoInstanceSize,
    uint TotalFrames,
    uint Directions,
    uint Unknown1,
    uint Unknown2,
    uint Width,
    uint Height
)
{
    // This header is reverse-engineered from QQT sprite containers. Unknown1/Unknown2 are still not fully named,
    // but downstream rendering treats them like base frame offsets. Width/Height behave like the declared canvas size.
    private static ReadOnlySpan<byte> ExpectedMagic => "QQF\u001ADIMG"u8;
    private static ReadOnlySpan<byte> MagicPrefix => "QQF\u001A"u8;
    private static ReadOnlySpan<byte> MagicSuffix => "IMG"u8;

    private const int MagicLength = 8;
    private const int MagicResyncScanLimit = 256;

    private const uint ImgVersionV1 = 65536;
    private const uint ImgVersionV2 = 65537;
    private const uint ExpectedFrameInfoSize = 24;

    public int FramesPerDirection
    {
        get
        {
            if (Directions == 0)
            {
                throw new InvalidDataException("Invalid IMG sprite header: directions is 0.");
            }

            if (TotalFrames % Directions != 0)
            {
                throw new InvalidDataException($"Invalid IMG sprite header: totalFrames({TotalFrames}) not divisible by directions({Directions}).");
            }

            return checked((int)(TotalFrames / Directions));
        }
    }

    public static SpriteHeader ReadFrom(BinaryReader reader)
    {
        long startPosition = reader.BaseStream.CanSeek ? reader.BaseStream.Position : 0;

        byte[] magic = reader.ReadBytes(MagicLength);
        if (magic.Length != MagicLength || !IsSupportedMagic(magic))
        {
            if (TryResyncToMagic(reader, startPosition))
            {
                magic = reader.ReadBytes(MagicLength);
                if (magic.Length == MagicLength && IsSupportedMagic(magic))
                {
                    // Resynced successfully; continue reading header fields.
                }
                else
                {
                    throw new InvalidDataException(BuildInvalidMagicHeaderMessage(magic));
                }
            }
            else
            {
                throw new InvalidDataException(BuildInvalidMagicHeaderMessage(magic));
            }
        }

        uint versionId = reader.ReadUInt32();
        uint frameInfoInstanceSize = reader.ReadUInt32();
        uint totalFrames = reader.ReadUInt32();
        uint directions = reader.ReadUInt32();
        uint unknown1 = reader.ReadUInt32();
        uint unknown2 = reader.ReadUInt32();
        uint width = reader.ReadUInt32();
        uint height = reader.ReadUInt32();

        if (versionId is not (ImgVersionV1 or ImgVersionV2))
        {
            throw new InvalidDataException($"Unexpected IMG version id: {versionId}.");
        }

        if (frameInfoInstanceSize != ExpectedFrameInfoSize)
        {
            throw new InvalidDataException($"Unexpected IMG frame info instance size: {frameInfoInstanceSize}.");
        }

        return new SpriteHeader(versionId, frameInfoInstanceSize, totalFrames, directions, unknown1, unknown2, width, height);
    }

    private static bool IsSupportedMagic(ReadOnlySpan<byte> magic)
    {
        if (magic.Length != MagicLength)
        {
            return false;
        }

        if (magic.SequenceEqual(ExpectedMagic))
        {
            return true;
        }

        return magic[..MagicPrefix.Length].SequenceEqual(MagicPrefix) &&
               magic.Slice(MagicPrefix.Length + 1, MagicSuffix.Length).SequenceEqual(MagicSuffix);
    }

    private static bool TryResyncToMagic(BinaryReader reader, long startPosition)
    {
        Stream stream = reader.BaseStream;
        if (!stream.CanSeek)
        {
            return false;
        }

        try
        {
            stream.Seek(startPosition, SeekOrigin.Begin);
            byte[] probe = reader.ReadBytes(MagicResyncScanLimit);
            if (probe.Length < MagicLength)
            {
                return false;
            }

            for (int i = 0; i + MagicLength <= probe.Length; i++)
            {
                if (IsSupportedMagic(probe.AsSpan(i, MagicLength)))
                {
                    stream.Seek(startPosition + i, SeekOrigin.Begin);
                    return true;
                }
            }

            return false;
        }
        catch
        {
            return false;
        }
    }

    private static string BuildInvalidMagicHeaderMessage(ReadOnlySpan<byte> gotMagic)
    {
        return $"Invalid IMG magic header. Expected '{ToEscapedAscii(ExpectedMagic)}' (hex: {ToHex(ExpectedMagic)}), got '{ToEscapedAscii(gotMagic)}' (hex: {ToHex(gotMagic)}).";
    }

    private static string ToHex(ReadOnlySpan<byte> bytes)
    {
        if (bytes.Length == 0)
        {
            return "";
        }

        var sb = new System.Text.StringBuilder(capacity: bytes.Length * 3 - 1);
        for (int i = 0; i < bytes.Length; i++)
        {
            if (i > 0)
            {
                sb.Append(' ');
            }

            sb.Append(bytes[i].ToString("X2", System.Globalization.CultureInfo.InvariantCulture));
        }

        return sb.ToString();
    }

    private static string ToEscapedAscii(ReadOnlySpan<byte> bytes)
    {
        if (bytes.Length == 0)
        {
            return "";
        }

        var sb = new System.Text.StringBuilder(capacity: bytes.Length * 4);
        foreach (byte b in bytes)
        {
            if (b is >= 0x20 and <= 0x7E && b != (byte)'\\' && b != (byte)'\'' && b != (byte)'"')
            {
                sb.Append((char)b);
                continue;
            }

            sb.Append("\\x");
            sb.Append(b.ToString("X2", System.Globalization.CultureInfo.InvariantCulture));
        }

        return sb.ToString();
    }
}
