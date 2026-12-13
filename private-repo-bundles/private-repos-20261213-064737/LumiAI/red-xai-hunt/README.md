# Red-XAI-Hunt

Custom full-site crawler for LumiAI. Node.js 20+, TypeScript source, single-file CJS bundle.

```
npm i && npm test
node dist/cli.cjs --url https://example.com/ --out ./out --depth 5 --max-pages 200
```

Streams NDJSON progress on stdout. Honours robots.txt, crawl-delay, sitemap.xml; concurrency with per-host politeness; URL + content-hash dedupe; retry/backoff on 429/5xx; resumable state; optional Playwright.
