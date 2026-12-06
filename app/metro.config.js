// Metro also watches ../shared (API types + client, reader protocol), imported as @shared/*.
// For Expo web (automated testing) the dev server proxies /api and /reader to the bookhub server
// (BOOKHUB_DEV_PROXY, default http://127.0.0.1:8090), so the app, the API and the reader iframe share
// one origin — the same arrangement as production web, where the Go server serves everything.
const http = require("http");
const path = require("path");
const { getDefaultConfig } = require("expo/metro-config");

const config = getDefaultConfig(__dirname);
config.watchFolders = [path.resolve(__dirname, "../shared")];
// The reader bundle ships as opaque `.bin` assets (scripts/sync-reader.sh, src/lib/readerBundle.ts).
config.resolver.assetExts = [...config.resolver.assetExts, "bin"];

const target = new URL(process.env.BOOKHUB_DEV_PROXY || "http://127.0.0.1:8090");
const proxied = /^\/(api|reader)(\/|$)/;

config.server = {
  ...config.server,
  enhanceMiddleware: (middleware) => (req, res, next) => {
    if (!proxied.test(req.url || "")) return middleware(req, res, next);
    const up = http.request(
      { host: target.hostname, port: target.port || 80, method: req.method, path: req.url, headers: { ...req.headers, host: target.host } },
      (r) => {
        res.writeHead(r.statusCode || 502, r.headers);
        r.pipe(res);
      },
    );
    up.on("error", (e) => {
      console.warn(`[dev proxy] ${req.method} ${req.url} failed: ${e.message}`);
      if (!res.headersSent) res.writeHead(502, { "content-type": "application/json; charset=utf-8" });
      res.end(JSON.stringify({ error: { code: "unavailable", message: `未能连接书库服务器（${target.host}）`, action: { kind: "retry", label: "重试" } } }));
    });
    req.pipe(up);
  },
};
module.exports = config;
