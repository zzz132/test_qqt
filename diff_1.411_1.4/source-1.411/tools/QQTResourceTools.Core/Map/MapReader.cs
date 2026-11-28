using System.Security.Cryptography;
using System.Text;

namespace QQTResourceTools.Core.Map;

public static class MapReader
{
    private const int ExpectedLayers = 3;
    private const int MaxTilesWidth = 256;
    private const int MaxTilesHeight = 256;
    private const uint MaxWallItemRuleCount = 100;
    private const uint MaxSpawnPointCount = 8;

    private static readonly MapPointGroupKind[] PointGroupOrder =
    [
        MapPointGroupKind.HiddenItemCells,
        MapPointGroupKind.SpawnGroupA,
        MapPointGroupKind.SpawnGroupB,
        MapPointGroupKind.ObjectiveCells,
    ];

    public static MapData Read(string mapFilePath)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(mapFilePath);
        using FileStream stream = new(mapFilePath, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
        return Read(stream);
    }

    public static MapData Read(Stream mapStream)
    {
        ArgumentNullException.ThrowIfNull(mapStream);
        if (!mapStream.CanRead)
        {
            throw new ArgumentException("Map stream must be readable.", nameof(mapStream));
        }

        using var copy = new MemoryStream();
        mapStream.CopyTo(copy);
        return Read(copy.ToArray());
    }

    public static MapData Read(ReadOnlySpan<byte> mapBytes)
    {
        byte[] bytes = mapBytes.ToArray();
        try
        {
            return Parse(bytes);
        }
        catch (EndOfStreamException ex)
        {
            throw new InvalidDataException("The map file is truncated.", ex);
        }
    }

    private static MapData Parse(byte[] bytes)
    {
        using var stream = new MemoryStream(bytes, writable: false);
        using var reader = new BinaryReader(stream, Encoding.UTF8, leaveOpen: true);
        MapHeader header = MapHeader.ReadFrom(reader);

        if (header.NativeRuleId == 0)
        {
            throw new InvalidDataException("Native rule id must not be zero.");
        }

        if (header.Width <= 0 || header.Width > MaxTilesWidth)
        {
            throw new InvalidDataException($"Invalid map width: {header.Width}.");
        }

        if (header.Height <= 0 || header.Height > MaxTilesHeight)
        {
            throw new InvalidDataException($"Invalid map height: {header.Height}.");
        }

        int width = header.Width;
        int height = header.Height;
        int cellCount = checked(width * height);

        var layers = new List<MapLayer>(ExpectedLayers);
        for (int layerIndex = 0; layerIndex < ExpectedLayers; layerIndex++)
        {
            int layerOffset = CheckedPosition(stream);
            int[] values = new int[cellCount];
            for (int index = 0; index < values.Length; index++)
            {
                values[index] = reader.ReadInt32();
            }

            layers.Add(new MapLayer(layerIndex, layerOffset, width, height, values));
        }

        int wallItemRuleCountOffset = CheckedPosition(stream);
        uint wallItemRuleCount = reader.ReadUInt32();
        if (wallItemRuleCount > MaxWallItemRuleCount)
        {
            throw new InvalidDataException($"Wall-item rule count {wallItemRuleCount} exceeds {MaxWallItemRuleCount}.");
        }

        var rules = new List<MapWallItemRule>(checked((int)wallItemRuleCount));
        var seenSceneIds = new HashSet<uint>();
        for (int index = 0; index < wallItemRuleCount; index++)
        {
            int offset = CheckedPosition(stream);
            uint sceneId = reader.ReadUInt32();
            uint minimum = reader.ReadUInt32();
            uint maximum = reader.ReadUInt32();
            uint probabilityBits = reader.ReadUInt32();
            float probability = BitConverter.UInt32BitsToSingle(probabilityBits);

            if (sceneId == 0)
            {
                throw new InvalidDataException($"Wall-item rule {index} has a zero scene id.");
            }

            if (!seenSceneIds.Add(sceneId))
            {
                throw new InvalidDataException($"Wall-item rule {index} repeats scene id {sceneId}.");
            }

            if (minimum > maximum || maximum > short.MaxValue)
            {
                throw new InvalidDataException($"Wall-item rule {index} has an invalid range {minimum}..{maximum}.");
            }

            if (!float.IsFinite(probability) || probability is < 0 or > 1)
            {
                throw new InvalidDataException($"Wall-item rule {index} has an invalid probability {probability}.");
            }

            rules.Add(new MapWallItemRule(index, offset, sceneId, minimum, maximum, probability, probabilityBits));
        }

        var pointGroups = new List<MapPointGroup>(PointGroupOrder.Length);
        foreach (MapPointGroupKind kind in PointGroupOrder)
        {
            int countOffset = CheckedPosition(stream);
            uint pointCount = reader.ReadUInt32();
            uint maximum = kind is MapPointGroupKind.SpawnGroupA or MapPointGroupKind.SpawnGroupB
                ? MaxSpawnPointCount
                : checked((uint)cellCount);
            if (pointCount > maximum)
            {
                throw new InvalidDataException($"{kind} point count {pointCount} exceeds {maximum}.");
            }

            int cellsOffset = CheckedPosition(stream);
            var points = new MapPoint[checked((int)pointCount)];
            var seenPoints = new HashSet<(ushort X, ushort Y)>();
            for (int index = 0; index < points.Length; index++)
            {
                int offset = CheckedPosition(stream);
                ushort y = reader.ReadUInt16();
                ushort x = reader.ReadUInt16();
                if (x >= width || y >= height)
                {
                    throw new InvalidDataException($"{kind} point {index} coordinate ({x},{y}) exceeds {width}x{height}.");
                }

                if (!seenPoints.Add((x, y)))
                {
                    throw new InvalidDataException($"{kind} point {index} repeats coordinate ({x},{y}).");
                }

                points[index] = new MapPoint(index, offset, x, y);
            }

            pointGroups.Add(new MapPointGroup(kind, countOffset, cellsOffset, points));
        }

        int finalOffset = CheckedPosition(stream);
        if (finalOffset != bytes.Length)
        {
            throw new InvalidDataException($"Map has {bytes.Length - finalOffset} unparsed trailing bytes.");
        }

        string sha256 = Convert.ToHexString(SHA256.HashData(bytes)).ToLowerInvariant();
        return new MapData(
            bytes.Length,
            sha256,
            wallItemRuleCountOffset,
            finalOffset,
            header,
            layers,
            rules,
            pointGroups);
    }

    private static int CheckedPosition(Stream stream) => checked((int)stream.Position);
}
