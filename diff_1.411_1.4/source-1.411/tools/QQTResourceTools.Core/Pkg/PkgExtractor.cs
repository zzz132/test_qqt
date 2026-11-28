using System.IO.Compression;
using QQTResourceTools.Core.IO;

namespace QQTResourceTools.Core.Pkg;

public static class PkgExtractor
{
    public static void Extract(string idxFilePath, string pkgFilePath, string outputDirectory, bool overwrite = true, bool validateSizes = true)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(idxFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(pkgFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputDirectory);

        using FileStream idx = File.OpenRead(idxFilePath);
        using FileStream pkg = File.OpenRead(pkgFilePath);
        Extract(idx, pkg, outputDirectory, overwrite, validateSizes);
    }

    public static async Task ExtractAsync(
        string idxFilePath,
        string pkgFilePath,
        string outputDirectory,
        bool overwrite = true,
        bool validateSizes = true,
        IProgress<PkgExtractionProgress>? progress = null,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(idxFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(pkgFilePath);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputDirectory);

        await using FileStream idx = File.OpenRead(idxFilePath);
        await using FileStream pkg = File.OpenRead(pkgFilePath);
        await ExtractAsync(idx, pkg, outputDirectory, overwrite, validateSizes, progress, cancellationToken).ConfigureAwait(false);
    }

    public static void Extract(Stream idxStream, Stream pkgStream, string outputDirectory, bool overwrite = true, bool validateSizes = true)
    {
        ArgumentNullException.ThrowIfNull(idxStream);
        ArgumentNullException.ThrowIfNull(pkgStream);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputDirectory);

        if (!pkgStream.CanSeek)
        {
            throw new ArgumentException("PKG stream must be seekable.", nameof(pkgStream));
        }

        Directory.CreateDirectory(outputDirectory);

        IReadOnlyList<IdxEntry> entries = IdxReader.Read(idxStream);
        foreach (IdxEntry entry in entries)
        {
            string outputPath = PathSafety.CombineInsideRoot(outputDirectory, entry.FileName);
            Directory.CreateDirectory(Path.GetDirectoryName(outputPath)!);

            if (!overwrite && File.Exists(outputPath))
            {
                continue;
            }

            using var boundedCompressed = new BoundedReadStream(pkgStream, entry.Offset, entry.CompressedSize);
            using var zlib = new ZLibStream(boundedCompressed, CompressionMode.Decompress, leaveOpen: true);

            FileMode fileMode = overwrite ? FileMode.Create : FileMode.CreateNew;
            using var output = new FileStream(outputPath, fileMode, FileAccess.Write, FileShare.Read);
            zlib.CopyTo(output);

            if (validateSizes && entry.UncompressedSize != (uint)output.Length)
            {
                throw new InvalidDataException(
                    $"Decompressed size mismatch for '{entry.FileName}'. Expected {entry.UncompressedSize}, got {output.Length}.");
            }
        }
    }

    public static async Task ExtractAsync(
        Stream idxStream,
        Stream pkgStream,
        string outputDirectory,
        bool overwrite = true,
        bool validateSizes = true,
        IProgress<PkgExtractionProgress>? progress = null,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(idxStream);
        ArgumentNullException.ThrowIfNull(pkgStream);
        ArgumentException.ThrowIfNullOrWhiteSpace(outputDirectory);

        if (!pkgStream.CanSeek)
        {
            throw new ArgumentException("PKG stream must be seekable.", nameof(pkgStream));
        }

        Directory.CreateDirectory(outputDirectory);

        IReadOnlyList<IdxEntry> entries = IdxReader.Read(idxStream);
        int total = entries.Count;

        for (int i = 0; i < total; i++)
        {
            cancellationToken.ThrowIfCancellationRequested();

            IdxEntry entry = entries[i];
            progress?.Report(new PkgExtractionProgress(i + 1, total, entry.FileName));

            string outputPath = PathSafety.CombineInsideRoot(outputDirectory, entry.FileName);
            Directory.CreateDirectory(Path.GetDirectoryName(outputPath)!);

            if (!overwrite && File.Exists(outputPath))
            {
                continue;
            }

            using var boundedCompressed = new BoundedReadStream(pkgStream, entry.Offset, entry.CompressedSize);
            using var zlib = new ZLibStream(boundedCompressed, CompressionMode.Decompress, leaveOpen: true);

            FileMode fileMode = overwrite ? FileMode.Create : FileMode.CreateNew;
            await using var output = new FileStream(outputPath, fileMode, FileAccess.Write, FileShare.Read, bufferSize: 64 * 1024, useAsync: true);
            await zlib.CopyToAsync(output, cancellationToken).ConfigureAwait(false);

            if (validateSizes && entry.UncompressedSize != (uint)output.Length)
            {
                throw new InvalidDataException(
                    $"Decompressed size mismatch for '{entry.FileName}'. Expected {entry.UncompressedSize}, got {output.Length}.");
            }
        }
    }

    public static async Task<byte[]> ReadEntryBytesAsync(
        string pkgFilePath,
        IdxEntry entry,
        CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(pkgFilePath);
        await using FileStream pkg = File.OpenRead(pkgFilePath);
        return await ReadEntryBytesAsync(pkg, entry, cancellationToken).ConfigureAwait(false);
    }

    public static async Task<byte[]> ReadEntryBytesAsync(
        Stream pkgStream,
        IdxEntry entry,
        CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(pkgStream);

        if (!pkgStream.CanSeek)
        {
            throw new ArgumentException("PKG stream must be seekable.", nameof(pkgStream));
        }

        if (entry.UncompressedSize > int.MaxValue)
        {
            throw new NotSupportedException($"Entry too large to buffer in memory: {entry.UncompressedSize} bytes.");
        }

        using var boundedCompressed = new BoundedReadStream(pkgStream, entry.Offset, entry.CompressedSize);
        using var zlib = new ZLibStream(boundedCompressed, CompressionMode.Decompress, leaveOpen: true);

        using var output = new MemoryStream(capacity: (int)entry.UncompressedSize);
        await zlib.CopyToAsync(output, cancellationToken).ConfigureAwait(false);
        return output.ToArray();
    }
}
