using QQTResourceTools.Core.IO;
using QQTResourceTools.Core.Pkg;

namespace QQTResourceTools.Core.Map;

public sealed class MapResourceResolver : IDisposable
{
    private readonly string _resourceRootDirectory;
    private readonly PackageSource _objectSource;
    private IReadOnlyDictionary<int, MapElemPropEntry>? _elementProperties;

    private MapResourceResolver(string resourceRootDirectory, PackageSource objectSource)
    {
        _resourceRootDirectory = resourceRootDirectory;
        _objectSource = objectSource;
    }

    public static MapResourceResolver CreateForResourceRoot(string resourceRootDirectory)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(resourceRootDirectory);

        string fullPath = Path.GetFullPath(resourceRootDirectory.Trim());
        string dataDirectory = fullPath;
        if (!HasObjectArchive(dataDirectory))
        {
            dataDirectory = Path.Combine(fullPath, "data");
        }

        string objectIdxPath = Path.Combine(dataDirectory, "object.idx");
        string objectPkgPath = Path.Combine(dataDirectory, "object.pkg");
        if (!File.Exists(objectIdxPath) || !File.Exists(objectPkgPath))
        {
            throw new FileNotFoundException(
                "未找到 data\\object.idx/object.pkg。请把资源根目录设为包含 data/ 和 object/ 的客户端目录。",
                objectIdxPath);
        }

        string rootDirectory = string.Equals(Path.GetFileName(dataDirectory), "data", StringComparison.OrdinalIgnoreCase)
            ? Path.GetDirectoryName(dataDirectory) ?? fullPath
            : fullPath;
        return new MapResourceResolver(rootDirectory, PackageSource.Open(objectIdxPath, objectPkgPath));
    }

    public IReadOnlyDictionary<int, MapElemPropEntry> LoadMapElemProps(CancellationToken cancellationToken = default)
    {
        cancellationToken.ThrowIfCancellationRequested();
        if (_elementProperties is not null)
        {
            return _elementProperties;
        }

        string virtualPath = "object/mapElem/mapElem.prop";
        if (!TryReadVirtualFileBytes(virtualPath, cancellationToken, out byte[] bytes))
        {
            throw new FileNotFoundException("未找到 object\\mapElem\\mapElem.prop。", virtualPath);
        }

        using var stream = new MemoryStream(bytes, writable: false);
        MapElemProp prop = MapElemPropReader.Read(stream);
        var result = new Dictionary<int, MapElemPropEntry>(prop.Entries.Count);
        foreach (MapElemPropEntry entry in prop.Entries)
        {
            result.TryAdd(entry.Id, entry);
        }

        _elementProperties = result;
        return result;
    }

    public bool TryReadVirtualFileBytes(
        string virtualPath,
        CancellationToken cancellationToken,
        out byte[] bytes)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(virtualPath);
        cancellationToken.ThrowIfCancellationRequested();

        string key = NormalizeVirtualPath(virtualPath);
        string loosePath = PathSafety.CombineInsideRoot(_resourceRootDirectory, key);
        if (File.Exists(loosePath))
        {
            bytes = File.ReadAllBytes(loosePath);
            return true;
        }

        if (_objectSource.Entries.TryGetValue(key, out IdxEntry? entry) && entry is not null)
        {
            bytes = PkgExtractor.ReadEntryBytesAsync(_objectSource.PkgStream, entry, cancellationToken).GetAwaiter().GetResult();
            return true;
        }

        bytes = [];
        return false;
    }

    public bool ContainsVirtualFile(string virtualPath)
    {
        ArgumentException.ThrowIfNullOrWhiteSpace(virtualPath);

        string key = NormalizeVirtualPath(virtualPath);
        string loosePath = PathSafety.CombineInsideRoot(_resourceRootDirectory, key);
        return File.Exists(loosePath) || _objectSource.Entries.ContainsKey(key);
    }

    public void Dispose()
    {
        _objectSource.Dispose();
    }

    private static bool HasObjectArchive(string directory) =>
        File.Exists(Path.Combine(directory, "object.idx")) &&
        File.Exists(Path.Combine(directory, "object.pkg"));

    private static string NormalizeVirtualPath(string path)
    {
        path = path.Replace('/', Path.DirectorySeparatorChar).Replace('\\', Path.DirectorySeparatorChar);
        return path.TrimStart(Path.DirectorySeparatorChar);
    }

    private sealed class PackageSource : IDisposable
    {
        private PackageSource(IReadOnlyDictionary<string, IdxEntry> entries, FileStream pkgStream)
        {
            Entries = entries;
            PkgStream = pkgStream;
        }

        public IReadOnlyDictionary<string, IdxEntry> Entries { get; }
        public FileStream PkgStream { get; }

        public static PackageSource Open(string idxPath, string pkgPath)
        {
            IReadOnlyList<IdxEntry> entries = IdxReader.Read(idxPath);
            var index = new Dictionary<string, IdxEntry>(entries.Count, StringComparer.OrdinalIgnoreCase);
            foreach (IdxEntry entry in entries)
            {
                index.TryAdd(NormalizeVirtualPath(entry.FileName), entry);
            }

            var pkgStream = new FileStream(pkgPath, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            return new PackageSource(index, pkgStream);
        }

        public void Dispose()
        {
            PkgStream.Dispose();
        }
    }
}
