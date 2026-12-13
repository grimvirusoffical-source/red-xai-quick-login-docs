package com.redxai.encrypt;
public class UnsafeFilenameException extends RedXAIException {
    public UnsafeFilenameException(String name, String why) {
        super("Refusing unsafe filename stored in the encrypted file (" + why + "): " + name);
    }
}
