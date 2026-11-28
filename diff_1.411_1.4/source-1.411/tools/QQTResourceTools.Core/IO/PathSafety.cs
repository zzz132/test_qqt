namespace QQTResourceTools.Core.IO;

public static class PathSafety
{
    // Extraction targets are always resolved against a trusted root and rejected if they become absolute
    // or escape the root after normalization. This is the main path traversal guard for PKG extraction.
    public static string CombineInsideRoot(string rootDirectory, string relativePath)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(rootDirectory);
        ArgumentException.ThrowIfNullOrWhiteSpace(relativePath);

        relativePath = relativePath.Replace('/', Path.DirectorySeparatorChar)
            .Replace('\\', Path.DirectorySeparatorChar);

        if (Path.IsPathRooted(relativePath))
        {
            throw new IOException($"Refusing to write rooted path: {relativePath}");
        }

        string rootFullPath = Path.GetFullPath(rootDirectory);
        if (!rootFullPath.EndsWith(Path.DirectorySeparatorChar))
        {
            rootFullPath += Path.DirectorySeparatorChar;
        }

        string combinedFullPath = Path.GetFullPath(Path.Combine(rootFullPath, relativePath));
        StringComparison comparison = OperatingSystem.IsWindows()
            ? StringComparison.OrdinalIgnoreCase
            : StringComparison.Ordinal;
        if (!combinedFullPath.StartsWith(rootFullPath, comparison))
        {
            throw new IOException($"Refusing to write path outside output directory: {relativePath}");
        }

        return combinedFullPath;
    }
}
