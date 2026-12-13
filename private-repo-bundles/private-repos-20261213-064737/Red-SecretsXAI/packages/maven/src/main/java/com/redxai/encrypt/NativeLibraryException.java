package com.redxai.encrypt;
public class NativeLibraryException extends RedXAIException {
    public NativeLibraryException() { super("Red-XAI native library (librsx) is missing or failed to load"); }
    public NativeLibraryException(String msg) { super(msg); }
}
