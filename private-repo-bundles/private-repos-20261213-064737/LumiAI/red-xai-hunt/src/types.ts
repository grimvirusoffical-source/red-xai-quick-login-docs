export type MediaType = "image" | "video" | "audio" | "text" | "page";

export interface HuntOptions {
  seedUrl: string;
  outDir: string;
  /** same-origin | subdomain | any */
  scope?: "same-origin" | "subdomain" | "any";
  maxDepth?: number;
  maxPages?: number;
  concurrency?: number;
  ratePerHost?: number;
  userAgent?: string;
  respectRobots?: boolean;
  useSitemap?: boolean;
  usePlaywright?: boolean;
  resume?: boolean;
  stateDir?: string;
  timeoutMs?: number;
  maxMediaBytes?: number;
  onProgress?: (ev: ProgressEvent) => void;
  /** Write NDJSON progress to stdout (default: true when onProgress is omitted). */
  jsonl?: boolean;
}

export interface ProgressEvent {
  type: "progress" | "item" | "log" | "done" | "error";
  pagesDone?: number;
  pagesQueued?: number;
  pagesTotalSeen?: number;
  mediaSaved?: number;
  bytesDownloaded?: number;
  etaSeconds?: number | null;
  stage?: string;
  message?: string;
  percent?: number;
  item?: ManifestItem;
  result?: HuntResult;
  error?: string;
}

export interface ManifestItem {
  id: string;
  url: string;
  type: MediaType;
  localPath: string;
  sha256: string;
  mime?: string;
  bytes?: number;
  width?: number | null;
  height?: number | null;
  duration?: number | null;
  textContext?: string;
  alt?: string;
  caption?: string;
  pageTitle?: string;
  pageUrl?: string;
  license?: string;
  author?: string;
  crawledAt: string;
}

export interface HuntResult {
  pagesVisited: number;
  mediaSaved: number;
  textPages: number;
  bytesDownloaded: number;
  duplicates: number;
  skippedRobots: number;
  errors: number;
  manifestPath: string;
  outDir: string;
  durationSeconds: number;
}
