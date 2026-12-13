export declare const FILE_EXT: string;
export declare const TEXT_PREFIX: string;
export declare const IMAGE_ERR: string;
export declare class RedXAIError extends Error {}
export declare class WrongPasswordError extends RedXAIError {}
export declare class NotRedSecretError extends RedXAIError {}
export declare class NativeLibraryError extends RedXAIError {}
export declare class SetupDeclinedError extends RedXAIError {}
export declare class UnsafeFilenameError extends RedXAIError {}
export declare class FileExistsRedXAIError extends RedXAIError {}
export type EasyOpts = {
  mode?: 'port' | 'password';
  portPath?: string;
  onSetupPrompt?: () => boolean;
  overwrite?: boolean;
  outDir?: string;
};
export declare function encryptFile(path: string, password: string | Buffer, opts?: EasyOpts): string;
export declare function decryptFile(path: string, password: string | Buffer, opts?: EasyOpts): string;
export declare function encryptText(text: string, password: string | Buffer, opts?: EasyOpts): string;
export declare function decryptText(blobOrStr: string | Buffer, password: string | Buffer, opts?: EasyOpts): string;
export declare function safeOutputName(name: string): string;
