import { EventEmitter } from "node:events";
export declare const ErrNotDeclared: -32001, ErrBadToken: -32002, ErrForbidden: -32003, ErrNotImplemented: -32004,
  ErrRate: -32005, ErrNotAvailable: -32006, ErrRefused: -32007;
export declare class LauncherError extends Error { code: number; }
export declare class NotLaunchedError extends Error {}
export interface Hello { protocol: number; launcher: string; app: string; services: string[]; build: number; }
export declare class Client extends EventEmitter {
  hello: Hello;
  static connect(env?: Record<string, string | undefined>): Promise<Client>;
  static dial(path: string, token: string): Promise<Client>;
  call<T = unknown>(method: string, params?: unknown): Promise<T>;
  close(): void;
  settings(): Promise<Record<string, string>>;
  setting(id: string): Promise<string>;
  setSetting(id: string, value: string): Promise<unknown>;
  claimWindow(): Promise<unknown>;
  ackWindow(id: string): Promise<unknown>;
  listing(): Promise<Record<string, unknown>>;
  licensed(): Promise<boolean>;
  updates(): Promise<Record<string, unknown>>;
  crash(exception: string, message: string, stack?: string[]): Promise<unknown>;
  breadcrumb(text: string): Promise<unknown>;
  event(name: string, props?: Record<string, unknown>): Promise<unknown>;
  screen(name: string): Promise<unknown>;
  flush(): Promise<unknown>;
  requestNotifications(): Promise<boolean>;
  notify(id: string, title: string, body: string, atMs?: number): Promise<unknown>;
  cancelNotification(id: string): Promise<unknown>;
  dataInfo(): Promise<Record<string, unknown>>;
  dataGet(key: string): Promise<{ value: string; found: boolean }>;
  dataPut(key: string, value: string): Promise<unknown>;
  dataDelete(key: string): Promise<unknown>;
  dataQuery(q: string, params?: Record<string, string>): Promise<unknown>;
  purchase(product: string): Promise<{ product: string; status: string; order: number }>;
  restore(): Promise<unknown>;
  player(): Promise<{ handle: string; avatar: string; available: boolean }>;
}
