package com.redxai.encrypt;
public class NotRedSecretException extends RedXAIException {
    public NotRedSecretException() { super("Not a Red-SecretXAI file"); }
    public NotRedSecretException(String msg) { super(msg); }
}
