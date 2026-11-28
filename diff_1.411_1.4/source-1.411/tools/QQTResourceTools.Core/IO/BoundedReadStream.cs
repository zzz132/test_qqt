using System.Diagnostics;

namespace QQTResourceTools.Core.IO;

public sealed class BoundedReadStream : Stream
{
    private readonly Stream _baseStream;
    private readonly long _startOffset;
    private readonly long _length;
    private long _position;

    public BoundedReadStream(Stream baseStream, long startOffset, long length)
    {
        ArgumentNullException.ThrowIfNull(baseStream);
        if (!baseStream.CanSeek)
        {
            throw new ArgumentException("Base stream must be seekable.", nameof(baseStream));
        }

        if (startOffset < 0)
        {
            throw new ArgumentOutOfRangeException(nameof(startOffset), startOffset, "Start offset must be non-negative.");
        }

        if (length < 0)
        {
            throw new ArgumentOutOfRangeException(nameof(length), length, "Length must be non-negative.");
        }

        _baseStream = baseStream;
        _startOffset = startOffset;
        _length = length;
        _position = 0;

        _baseStream.Seek(_startOffset, SeekOrigin.Begin);
    }

    public override bool CanRead => true;
    public override bool CanSeek => true;
    public override bool CanWrite => false;
    public override long Length => _length;

    public override long Position
    {
        get => _position;
        set => Seek(value, SeekOrigin.Begin);
    }

    public override void Flush() { }

    public override int Read(byte[] buffer, int offset, int count)
    {
        ArgumentNullException.ThrowIfNull(buffer);

        long remaining = _length - _position;
        if (remaining <= 0)
        {
            return 0;
        }

        int toRead = (int)Math.Min(count, remaining);
        int read = _baseStream.Read(buffer, offset, toRead);
        _position += read;
        return read;
    }

    public override int Read(Span<byte> buffer)
    {
        long remaining = _length - _position;
        if (remaining <= 0)
        {
            return 0;
        }

        int toRead = (int)Math.Min(buffer.Length, remaining);
        int read = _baseStream.Read(buffer[..toRead]);
        _position += read;
        return read;
    }

    public override ValueTask<int> ReadAsync(Memory<byte> buffer, CancellationToken cancellationToken = default)
    {
        long remaining = _length - _position;
        if (remaining <= 0)
        {
            return ValueTask.FromResult(0);
        }

        int toRead = (int)Math.Min(buffer.Length, remaining);
        return ReadAsyncCore(buffer[..toRead], cancellationToken);
    }

    private async ValueTask<int> ReadAsyncCore(Memory<byte> buffer, CancellationToken cancellationToken)
    {
        int read = await _baseStream.ReadAsync(buffer, cancellationToken).ConfigureAwait(false);
        _position += read;
        return read;
    }

    public override long Seek(long offset, SeekOrigin origin)
    {
        long newPosition = origin switch
        {
            SeekOrigin.Begin => offset,
            SeekOrigin.Current => _position + offset,
            SeekOrigin.End => _length + offset,
            _ => throw new ArgumentOutOfRangeException(nameof(origin), origin, "Unknown seek origin."),
        };

        if (newPosition < 0 || newPosition > _length)
        {
            throw new IOException($"Attempted to seek outside of bounded stream range (0..{_length}).");
        }

        _baseStream.Seek(_startOffset + newPosition, SeekOrigin.Begin);
        _position = newPosition;
        return _position;
    }

    public override void SetLength(long value) =>
        throw new NotSupportedException();

    public override void Write(byte[] buffer, int offset, int count) =>
        throw new NotSupportedException();

    protected override void Dispose(bool disposing)
    {
        Debug.Assert(!_baseStream.CanWrite);
        base.Dispose(disposing);
    }
}

