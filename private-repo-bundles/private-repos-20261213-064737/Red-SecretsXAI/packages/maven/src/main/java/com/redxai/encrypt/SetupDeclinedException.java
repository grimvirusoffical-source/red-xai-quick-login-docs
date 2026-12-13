package com.redxai.encrypt;
public class SetupDeclinedException extends RedXAIException {
    public SetupDeclinedException() {
        super("Keymap setup was declined, so nothing was encrypted. Run again and accept, or use mode=\"password\".");
    }
}
