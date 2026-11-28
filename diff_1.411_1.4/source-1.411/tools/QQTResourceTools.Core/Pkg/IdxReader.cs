using QQTResourceTools.Core.Text;

namespace QQTResourceTools.Core.Pkg;

public static class IdxReader
{
    // The observed IDX layout starts with four uint32 values:
    // magic, file count, table offset, and table size. Entry names are GBK-encoded and each entry carries
    // a flag field that has only been seen as 0 in known QQT archives, so non-zero values are rejected.
    public static IReadOnlyList<IdxEntry> Read(string idxFilePath)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(idxFilePath);
        using FileStream stream = File.OpenRead(idxFilePath);
        return Read(stream);
    }

    public static IReadOnlyList<IdxEntry> Read(Stream idxStream)
    {
        ArgumentNullException.ThrowIfNull(idxStream);
        if (!idxStream.CanRead)
        {
            throw new ArgumentException("IDX stream must be readable.", nameof(idxStream));
        }

        CodePages.EnsureRegistered();

        using var reader = new BinaryReader(idxStream, CodePages.Gbk, leaveOpen: true);

        IdxHeader header = IdxHeader.ReadFrom(reader);
        if (header.Magic != IdxHeader.ExpectedMagic)
        {
            throw new InvalidDataException($"IDX magic mismatch. Expected {IdxHeader.ExpectedMagic}, got {header.Magic}.");
        }

        if (idxStream.CanSeek && header.TableOffset != idxStream.Position)
        {
            idxStream.Seek(header.TableOffset, SeekOrigin.Begin);
        }

        var entries = new List<IdxEntry>(checked((int)header.FileCount));
        for (uint i = 0; i < header.FileCount; i++)
        {
            ushort nameLength = reader.ReadUInt16();
            byte[] nameBytes = reader.ReadBytes(nameLength);
            if (nameBytes.Length != nameLength)
            {
                throw new EndOfStreamException("Unexpected end of IDX while reading file name.");
            }

            string fileName = CodePages.Gbk.GetString(nameBytes);

            uint flag = reader.ReadUInt32();
            if (flag != 0)
            {
                throw new InvalidDataException($"IDX entry flag must be 0 but got {flag} (file: {fileName}).");
            }

            uint offset = reader.ReadUInt32();
            uint originalSize = reader.ReadUInt32();
            uint compressedSize = reader.ReadUInt32();

            entries.Add(new IdxEntry(fileName, offset, originalSize, compressedSize));
        }

        return entries;
    }
}

