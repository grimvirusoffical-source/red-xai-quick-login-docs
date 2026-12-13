package com.redxai.encrypt;
public class WrongPasswordException extends RedXAIException {
    public WrongPasswordException() { super("Wrong password or the file was changed"); }
    public WrongPasswordException(String msg) { super(msg); }
}
