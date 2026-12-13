/* Red Secrets Portal: red-X image engine. Draws images with JF's own red-X encoder
   (redsecretsxai._image.encode_image, shipped as compiled bytecode and run by Pyodide) and reads them
   with rsx's C++ decoder (rsxi_decode_image in rsx.wasm). k-of-n image sets use JF's fountain_encode
   (RXFC chunks: scheme 0 = every part needed, scheme 1 = any k of n). No other encoder is used. */
(function (root) {
  "use strict";
  var py = null, ready = null, fns = null;
  function load(base) {
    if (ready) return ready;
    base = base || "/py/";
    ready = new Promise(function (resolve, reject) {
      function go() {
        root.loadPyodide({ indexURL: base, stdout: function () {}, stderr: function () {} }).then(function (p) {
          py = p;
          return p.loadPackage(["numpy", "pillow"], { messageCallback: function () {} });
        }).then(function () {
          return fetch(base + "rsxpkg.zip").then(function (r) { if (!r.ok) throw new Error("engine files missing"); return r.arrayBuffer(); });
        }).then(function (buf) {
          py.FS.writeFile("/rsxpkg.zip", new Uint8Array(buf));
          py.runPython("import sys\nsys.path.insert(0,'/rsxpkg.zip')\nimport rsx_qr_bridge\nfrom redsecretsxai import fountain_encode as _fc\n" +
            "def _enc(b):\n    return rsx_qr_bridge.encode_qr(bytes(b))\n" +
            "def _pack(b,k,n,s):\n    return [bytes(c) for c in _fc.pack(bytes(b),int(k),int(n),int(s))]\n" +
            "def _unpack(cs):\n    return bytes(_fc.unpack([bytes(c) for c in cs]))\n");
          fns = { enc: py.globals.get("_enc"), pack: py.globals.get("_pack"), unpack: py.globals.get("_unpack") };
          resolve(true);
        }).catch(reject);
      }
      if (root.loadPyodide) go();
      else { var s = document.createElement("script"); s.src = base + "pyodide.js"; s.onload = go; s.onerror = function () { reject(new Error("Could not load the red-X engine")); }; document.head.appendChild(s); }
    });
    return ready;
  }
  function need() { if (!fns) throw new Error("The red-X engine is still loading. Try again in a moment."); }
  function toPy(bytes) { return py.toPy(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes)); }
  function out(pyBytes) { var r = pyBytes.toJs(); pyBytes.destroy && pyBytes.destroy(); return r; }
  function encode(bytes) {          /* bytes -> PNG bytes (synchronous once loaded) */
    need(); var a = toPy(bytes);
    try { var r = fns.enc(a); var png = r.toJs(); r.destroy(); return new Uint8Array(png); }
    finally { a.destroy(); }
  }
  function pack(bytes, k, n, scheme) {
    need(); var a = toPy(bytes);
    try { var r = fns.pack(a, k, n, scheme); var list = r.toJs(); r.destroy(); return list.map(function (c) { return new Uint8Array(c); }); }
    finally { a.destroy(); }
  }
  function unpack(chunks) {
    need(); var a = py.toPy(chunks.map(function (c) { return py.toPy(c); }));
    try { var r = fns.unpack(a); var b = r.toJs(); r.destroy(); return new Uint8Array(b); }
    finally { a.destroy(); }
  }
  function isChunk(b) { return b && b.length > 4 && b[0] === 0x52 && b[1] === 0x58 && b[2] === 0x46 && b[3] === 0x43; }
  root.RedX = { load: load, encode: encode, pack: pack, unpack: unpack, isChunk: isChunk, ready: function () { return !!fns; } };
})(typeof self !== "undefined" ? self : globalThis);
