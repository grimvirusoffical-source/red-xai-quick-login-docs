import fs from "node:fs";
import path from "node:path";

export interface CrawlState {
  seedUrl: string;
  visited: Record<string, { status: number; at: number }>;
  queue: { url: string; depth: number }[];
  contentHashes: string[];
  startedAt: string;
  updatedAt: string;
}

export class StateStore {
  private file: string;
  state: CrawlState;

  constructor(stateDir: string, seedUrl: string, resume: boolean) {
    fs.mkdirSync(stateDir, { recursive: true });
    this.file = path.join(stateDir, "hunt-state.json");
    if (resume && fs.existsSync(this.file)) {
      this.state = JSON.parse(fs.readFileSync(this.file, "utf8"));
      if (this.state.seedUrl !== seedUrl) {
        // different crawl — start fresh but keep file versioned
        this.state = this.empty(seedUrl);
      }
    } else {
      this.state = this.empty(seedUrl);
    }
  }

  private empty(seedUrl: string): CrawlState {
    return {
      seedUrl,
      visited: {},
      queue: [],
      contentHashes: [],
      startedAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    };
  }

  isVisited(url: string) {
    return url in this.state.visited;
  }

  markVisited(url: string, status: number) {
    this.state.visited[url] = { status, at: Date.now() };
  }

  hasContentHash(h: string) {
    return this.state.contentHashes.includes(h);
  }

  addContentHash(h: string) {
    this.state.contentHashes.push(h);
    if (this.state.contentHashes.length > 200_000) this.state.contentHashes = this.state.contentHashes.slice(-150_000);
  }

  setQueue(q: { url: string; depth: number }[]) {
    this.state.queue = q;
  }

  save() {
    this.state.updatedAt = new Date().toISOString();
    const tmp = this.file + ".tmp";
    fs.writeFileSync(tmp, JSON.stringify(this.state));
    fs.renameSync(tmp, this.file);
  }
}
