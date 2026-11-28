namespace QQTResourceTools.Core.Pkg;

public sealed record IdxEntry(
    string FileName,
    uint Offset,
    uint UncompressedSize,
    uint CompressedSize
);

