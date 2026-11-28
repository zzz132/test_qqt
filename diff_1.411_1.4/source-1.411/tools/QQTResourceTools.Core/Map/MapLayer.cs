namespace QQTResourceTools.Core.Map;

public sealed class MapLayer
{
    private readonly int[] _values;

    public MapLayer(int index, int offset, int width, int height, int[] values)
    {
        if (index < 0)
        {
            throw new ArgumentOutOfRangeException(nameof(index), index, "Index must not be negative.");
        }

        if (offset < 0)
        {
            throw new ArgumentOutOfRangeException(nameof(offset), offset, "Offset must not be negative.");
        }

        if (width <= 0)
        {
            throw new ArgumentOutOfRangeException(nameof(width), width, "Width must be positive.");
        }

        if (height <= 0)
        {
            throw new ArgumentOutOfRangeException(nameof(height), height, "Height must be positive.");
        }

        ArgumentNullException.ThrowIfNull(values);
        if (values.Length != checked(width * height))
        {
            throw new ArgumentException($"Expected {width}x{height}={width * height} values, got {values.Length}.", nameof(values));
        }

        Index = index;
        Offset = offset;
        Width = width;
        Height = height;
        _values = values;
    }

    public int Index { get; }
    public int Offset { get; }
    public int Width { get; }
    public int Height { get; }
    public int ByteLength => checked(_values.Length * sizeof(int));
    public IReadOnlyList<int> Values => _values;

    public int GetRawValue(int x, int y)
    {
        ValidateCoordinates(x, y);
        return _values[checked(y * Width + x)];
    }

    public MapElement GetElement(int x, int y)
    {
        return new MapElement(GetRawValue(x, y));
    }

    private void ValidateCoordinates(int x, int y)
    {
        if ((uint)x >= (uint)Width)
        {
            throw new ArgumentOutOfRangeException(nameof(x), x, $"x must be in range [0, {Width}).");
        }

        if ((uint)y >= (uint)Height)
        {
            throw new ArgumentOutOfRangeException(nameof(y), y, $"y must be in range [0, {Height}).");
        }
    }
}
