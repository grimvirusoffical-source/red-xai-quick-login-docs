package com.redxai.encrypt;

import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.*;

public final class SafeNames {
    private static final Set<String> RESERVED = new HashSet<>(Arrays.asList(
        "CON","PRN","AUX","NUL","CONIN$","CONOUT$",
        "COM1","COM2","COM3","COM4","COM5","COM6","COM7","COM8","COM9",
        "LPT1","LPT2","LPT3","LPT4","LPT5","LPT6","LPT7","LPT8","LPT9"
    ));
    private SafeNames() {}

    public static String safeOutputName(String name) {
        if (name == null || name.isEmpty()) throw new UnsafeFilenameException(name, "empty");
        for (int i = 0; i < name.length(); i++) {
            char c = name.charAt(i);
            if (c < 32 || c == 127) throw new UnsafeFilenameException(name, "NUL/control character");
        }
        if (name.indexOf('/') >= 0 || name.indexOf('\\') >= 0)
            throw new UnsafeFilenameException(name, "path separator");
        if (name.equals(".") || name.equals("..") || name.contains(".."))
            throw new UnsafeFilenameException(name, "'..' / '.'");
        if (name.indexOf(':') >= 0) throw new UnsafeFilenameException(name, "drive letter / stream ':'");
        if (Paths.get(name).isAbsolute()) throw new UnsafeFilenameException(name, "absolute path");
        if (name.replace(".", "").isEmpty()) throw new UnsafeFilenameException(name, "dot-only name");
        if (name.endsWith(".") || name.endsWith(" ")) throw new UnsafeFilenameException(name, "trailing dot/space");
        String stem = name.split("\\.", 2)[0].replaceAll("\\s+$", "").toUpperCase(Locale.ROOT);
        if (RESERVED.contains(stem)) throw new UnsafeFilenameException(name, "Windows reserved name");
        if (name.getBytes(StandardCharsets.UTF_8).length > 255)
            throw new UnsafeFilenameException(name, "too long");
        return name;
    }

    public static Path resolveOutput(Path outDir, String name, boolean overwrite) {
        String safe = safeOutputName(name);
        Path dir = outDir.toAbsolutePath().normalize();
        Path path = dir.resolve(safe).normalize();
        if (!path.getParent().equals(dir)) throw new UnsafeFilenameException(name, "escapes output directory");
        if (Files.exists(path) && !overwrite) throw new FileExistsRedXAIException(path.toString());
        try {
            if (Files.exists(path) && Files.isSymbolicLink(path))
                throw new UnsafeFilenameException(name, "output path is a symlink");
        } catch (UnsafeFilenameException e) { throw e; }
        catch (Exception ignored) {}
        return path;
    }
}
