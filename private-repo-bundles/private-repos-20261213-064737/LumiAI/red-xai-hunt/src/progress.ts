import type { ProgressEvent } from "./types.js";

/** Emit progress events via callback and optionally newline-delimited JSON on stdout. */
export class ProgressBus {
  private started = Date.now();
  private pagesDone = 0;
  private pagesQueued = 0;
  private pagesTotalSeen = 0;
  private mediaSaved = 0;
  private bytes = 0;
  private stage = "starting";
  constructor(private onProgress?: (ev: ProgressEvent) => void, private toStdout = false) {}

  setQueue(done: number, queued: number, totalSeen: number) {
    this.pagesDone = done;
    this.pagesQueued = queued;
    this.pagesTotalSeen = totalSeen;
    this.emit({ type: "progress" });
  }

  addMedia(bytes: number) {
    this.mediaSaved += 1;
    this.bytes += bytes;
    this.emit({ type: "progress" });
  }

  setStage(stage: string) {
    this.stage = stage;
    this.emit({ type: "progress" });
  }

  log(message: string) {
    this.emit({ type: "log", message });
  }

  done(result: import("./types.js").HuntResult) {
    this.emit({ type: "done", result, percent: 100, etaSeconds: 0 });
  }

  error(error: string) {
    this.emit({ type: "error", error });
  }

  item(item: import("./types.js").ManifestItem) {
    this.emit({ type: "item", item });
  }

  private emit(extra: Partial<ProgressEvent> = {}) {
    const total = Math.max(1, this.pagesTotalSeen);
    const percent = extra.percent ?? Math.min(99, (this.pagesDone / total) * 100);
    const elapsed = (Date.now() - this.started) / 1000;
    const pageRate = this.pagesDone > 0 ? this.pagesDone / elapsed : 0;
    const remaining = Math.max(0, this.pagesQueued);
    const etaSeconds = extra.etaSeconds !== undefined ? extra.etaSeconds : (pageRate > 0 ? remaining / pageRate : null);
    const ev: ProgressEvent = {
      type: (extra.type as ProgressEvent["type"]) || "progress",
      pagesDone: this.pagesDone,
      pagesQueued: this.pagesQueued,
      pagesTotalSeen: this.pagesTotalSeen,
      mediaSaved: this.mediaSaved,
      bytesDownloaded: this.bytes,
      etaSeconds,
      percent,
      stage: this.stage,
      ...extra,
    };
    this.onProgress?.(ev);
    if (this.toStdout) {
      try { process.stdout.write(JSON.stringify(ev) + "\n"); } catch { /* */ }
    }
  }
}
