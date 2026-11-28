[CmdletBinding()]
param(
	[Parameter(Mandatory = $true)][string] $ClientPath,
	[Parameter(Mandatory = $true)][string] $IconPath
)

$ErrorActionPreference = 'Stop'
$client = (Resolve-Path -LiteralPath $ClientPath).Path
$icon = (Resolve-Path -LiteralPath $IconPath).Path

Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;

public static class ClientIconResourceEditor
{
    private const int RtIcon = 3;
    private const int RtGroupIcon = 14;

    private sealed class ResourceName
    {
        public ushort? Id;
        public string Text;
    }

    private sealed class ResourceEntry
    {
        public int Type;
        public ResourceName Name;
        public ushort Language;
    }

    private delegate bool EnumNamesCallback(IntPtr module, IntPtr type, IntPtr name, IntPtr parameter);
    private delegate bool EnumLanguagesCallback(IntPtr module, IntPtr type, IntPtr name, ushort language, IntPtr parameter);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr BeginUpdateResourceW(string fileName, bool deleteExistingResources);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool UpdateResourceW(IntPtr update, IntPtr type, IntPtr name, ushort language, byte[] data, uint size);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool UpdateResourceW(IntPtr update, IntPtr type, IntPtr name, ushort language, IntPtr data, uint size);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool EndUpdateResourceW(IntPtr update, bool discard);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool EnumResourceNamesW(IntPtr module, IntPtr type, EnumNamesCallback callback, IntPtr parameter);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool EnumResourceLanguagesW(IntPtr module, IntPtr type, IntPtr name, EnumLanguagesCallback callback, IntPtr parameter);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr LoadLibraryExW(string fileName, IntPtr file, uint flags);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool FreeLibrary(IntPtr module);

    public static void Replace(string executable, string iconFile)
    {
        byte[] ico = File.ReadAllBytes(iconFile);
        if (ico.Length < 6 || ReadU16(ico, 0) != 0 || ReadU16(ico, 2) != 1)
            throw new InvalidDataException("Icon file is not a valid ICO.");
        int count = ReadU16(ico, 4);
        if (count == 0 || ico.Length < 6 + count * 16)
            throw new InvalidDataException("ICO directory is truncated or empty.");

        IntPtr module = LoadLibraryExW(executable, IntPtr.Zero, 0x00000002 | 0x00000020);
        if (module == IntPtr.Zero)
            throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "Could not read Client.exe resources.");

        var resources = new List<ResourceEntry>();
        try
        {
            EnumResourceNames(module, RtGroupIcon, resources);
            EnumResourceNames(module, RtIcon, resources);
        }
        finally
        {
            FreeLibrary(module);
        }

        IntPtr update = BeginUpdateResourceW(executable, false);
        if (update == IntPtr.Zero)
            throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "Could not begin updating Client.exe resources.");

        bool committed = false;
        try
        {
            foreach (ResourceEntry resource in resources)
                Update(update, resource.Type, resource.Name, resource.Language, null);

            using (var group = new MemoryStream())
            using (var writer = new BinaryWriter(group))
            {
                writer.Write((ushort)0);
                writer.Write((ushort)1);
                writer.Write((ushort)count);
                for (int i = 0; i < count; i++)
                {
                    int entry = 6 + i * 16;
                    uint size = ReadU32(ico, entry + 8);
                    uint offset = ReadU32(ico, entry + 12);
                    if (size == 0 || offset > (uint)ico.Length || size > (uint)ico.Length - offset)
                        throw new InvalidDataException("ICO image data is outside the file bounds.");
                    ushort imageId = checked((ushort)(500 + i));
                    byte[] image = new byte[checked((int)size)];
                    Buffer.BlockCopy(ico, (int)offset, image, 0, (int)size);
                    Update(update, RtIcon, new ResourceName { Id = imageId }, 0, image);

                    writer.Write(ico, entry, 12);
                    writer.Write(imageId);
                }
                Update(update, RtGroupIcon, new ResourceName { Id = 1 }, 0, group.ToArray());
            }

            if (!EndUpdateResourceW(update, false))
                throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "Could not save Client.exe icon resources.");
            committed = true;
        }
        finally
        {
            if (!committed)
                EndUpdateResourceW(update, true);
        }
    }

    private static void EnumResourceNames(IntPtr module, int typeId, List<ResourceEntry> result)
    {
        var callback = new EnumNamesCallback((m, type, name, parameter) =>
        {
            ResourceName resourceName = ReadName(name);
            var languageCallback = new EnumLanguagesCallback((lm, lt, ln, language, lp) =>
            {
                result.Add(new ResourceEntry { Type = typeId, Name = resourceName, Language = language });
                return true;
            });
            if (!EnumResourceLanguagesW(module, new IntPtr(typeId), name, languageCallback, IntPtr.Zero))
                throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "Could not enumerate icon resource languages.");
            GC.KeepAlive(languageCallback);
            return true;
        });
        if (!EnumResourceNamesW(module, new IntPtr(typeId), callback, IntPtr.Zero))
        {
            int error = Marshal.GetLastWin32Error();
            if (error != 1813) // ERROR_RESOURCE_TYPE_NOT_FOUND
                throw new System.ComponentModel.Win32Exception(error, "Could not enumerate existing icon resources.");
        }
        GC.KeepAlive(callback);
    }

    private static ResourceName ReadName(IntPtr name)
    {
        long value = name.ToInt64();
        if (value >= 0 && value <= ushort.MaxValue)
            return new ResourceName { Id = (ushort)value };
        return new ResourceName { Text = Marshal.PtrToStringUni(name) };
    }

    private static void Update(IntPtr handle, int typeId, ResourceName name, ushort language, byte[] data)
    {
        IntPtr resourceName = MakeName(name);
        try
        {
            bool ok = data == null
                ? UpdateResourceW(handle, new IntPtr(typeId), resourceName, language, IntPtr.Zero, 0)
                : UpdateResourceW(handle, new IntPtr(typeId), resourceName, language, data, (uint)data.Length);
            if (!ok)
                throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error(), "Could not update icon resources in Client.exe.");
        }
        finally
        {
            if (name.Id == null)
                Marshal.FreeHGlobal(resourceName);
        }
    }

    private static IntPtr MakeName(ResourceName name)
    {
        return name.Id.HasValue ? new IntPtr(name.Id.Value) : Marshal.StringToHGlobalUni(name.Text);
    }

    private static ushort ReadU16(byte[] data, int offset)
    {
        return (ushort)(data[offset] | (data[offset + 1] << 8));
    }

    private static uint ReadU32(byte[] data, int offset)
    {
        return (uint)(data[offset] | (data[offset + 1] << 8) | (data[offset + 2] << 16) | (data[offset + 3] << 24));
    }
}
'@

[ClientIconResourceEditor]::Replace($client, $icon)
