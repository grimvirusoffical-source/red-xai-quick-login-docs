// Builds the portal's Python assets: Pyodide runtime + numpy/Pillow wheels (unchanged upstream files)
// and JF's unmodified redsecretsxai package compiled to bytecode only (.pyc, no .py source shipped).
import { createRequire } from "module"; const { loadPyodide } = createRequire("/workspace/portal-build-tmp/")("pyodide");
import fs from "fs"; import path from "path";
const HERE = "/workspace/red-secretsxai-messenger";
const OUT = process.argv[2] || path.join(HERE, "Portal-public/py");
const PYO = "/workspace/portal-build-tmp/node_modules/pyodide";
fs.mkdirSync(OUT, { recursive: true });
for (const f of ["pyodide.js", "pyodide.mjs", "pyodide.asm.mjs", "pyodide.asm.wasm", "python_stdlib.zip", "pyodide-lock.json"])
  fs.copyFileSync(path.join(PYO, f), path.join(OUT, f));
{ // trim the lock file to only the packages actually shipped (numpy, pillow)
  const lock = JSON.parse(fs.readFileSync(path.join(PYO, "pyodide-lock.json"), "utf8"));
  const keep = {}; for (const k of ["numpy", "pillow"]) keep[k] = lock.packages[k];
  lock.packages = keep; fs.writeFileSync(path.join(OUT, "pyodide-lock.json"), JSON.stringify(lock));
}
for (const f of fs.readdirSync(PYO)) if (/^(numpy|pillow)-.*\.whl$/.test(f)) fs.copyFileSync(path.join(PYO, f), path.join(OUT, f));
const py = await loadPyodide();
const src = path.join(HERE, "Python/app_packages/redsecretsxai");
py.FS.mkdirTree("/b/redsecretsxai");
for (const f of fs.readdirSync(src)) if (f.endsWith(".py")) py.FS.writeFile("/b/redsecretsxai/" + f, fs.readFileSync(path.join(src, f)));
py.FS.writeFile("/b/rsx_qr_bridge.py", fs.readFileSync(path.join(HERE, "Python/bridge/rsx_qr_bridge.py")));
py.runPython(`
import compileall, os, zipfile
compileall.compile_dir('/b', legacy=True, quiet=1)
with zipfile.ZipFile('/b.zip','w',zipfile.ZIP_DEFLATED) as z:
    for root,_,files in os.walk('/b'):
        for f in files:
            if f.endswith('.pyc'):
                p=os.path.join(root,f); z.write(p, os.path.relpath(p,'/b'))
`);
fs.writeFileSync(path.join(OUT, "rsxpkg.zip"), py.FS.readFile("/b.zip"));
console.log(fs.readdirSync(OUT).map(f => f + " " + fs.statSync(path.join(OUT, f)).size).join("\n"));
