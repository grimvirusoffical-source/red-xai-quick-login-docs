package com.redxai.encrypt;
public class FileExistsRedXAIException extends RedXAIException {
    public FileExistsRedXAIException(String path) {
        super(path + " already exists — not overwriting. Move it away or pass overwrite=true.");
    }
}
