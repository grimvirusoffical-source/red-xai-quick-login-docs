using System.Text;

namespace RedXAI.Encrypt;

public class UnsafeNameException : RedXAIException
{
    public UnsafeNameException(string name, string why)
        : base($"Refusing unsafe filename stored in the encrypted file ({why}): {name}") { }
}

public class OutputExistsException : RedXAIException
{
    public OutputExistsException(string path)
        : base($"{path} already exists — not overwriting. Move it away or pass overwrite: true.") { }
}

public static class SafeNames
{
    static readonly HashSet<string> Reserved = new(StringComparer.OrdinalIgnoreCase)
    {
        "CON","PRN","AUX","NUL","CONIN$","CONOUT$",
        "COM1","COM2","COM3","COM4","COM5","COM6","COM7","COM8","COM9",
        "LPT1","LPT2","LPT3","LPT4","LPT5","LPT6","LPT7","LPT8","LPT9",
    };

    public static string SafeOutputName(string name)
    {
        if (string.IsNullOrEmpty(name)) throw new UnsafeNameException(name ?? "", "empty");
        foreach (var c in name)
            if (c < 32 || c == 127) throw new UnsafeNameException(name, "NUL/control character");
        if (name.Contains('/') || name.Contains('\\')) throw new UnsafeNameException(name, "path separator");
        if (name is "." or ".." || name.Contains("..")) throw new UnsafeNameException(name, "'..' / '.'");
        if (name.Contains(':')) throw new UnsafeNameException(name, "drive letter / stream ':'");
        if (Path.IsPathRooted(name)) throw new UnsafeNameException(name, "absolute path");
        if (name.Trim('.').Length == 0) throw new UnsafeNameException(name, "dot-only name");
        if (name.EndsWith('.') || name.EndsWith(' ')) throw new UnsafeNameException(name, "trailing dot/space");
        var stem = name.Split('.')[0].TrimEnd().ToUpperInvariant();
        if (Reserved.Contains(stem)) throw new UnsafeNameException(name, "Windows reserved name");
        if (Encoding.UTF8.GetByteCount(name) > 255) throw new UnsafeNameException(name, "too long");
        return name;
    }

    public static string ResolveOutput(string outDir, string name, bool overwrite)
    {
        var safe = SafeOutputName(name);
        var dir = Path.GetFullPath(string.IsNullOrEmpty(outDir) ? "." : outDir);
        var path = Path.Combine(dir, safe);
        if (Path.GetDirectoryName(path) != dir) throw new UnsafeNameException(name, "escapes output directory");
        if (File.Exists(path) && !overwrite) throw new OutputExistsException(path);
        if (File.Exists(path) && (File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0)
            throw new UnsafeNameException(name, "output path is a symlink");
        return path;
    }
}
