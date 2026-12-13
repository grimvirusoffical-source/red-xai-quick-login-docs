"""Versioned model registry. Each version is a folder data/lumi/models/<Family>/<Family>-vN/ holding model.json
plus artifacts (LoRA adapter, merged checkpoint, GGUF). The folder scan IS the index, so nothing can drift."""
from __future__ import annotations

import json
import re
import shutil
import threading
import time
import zipfile
from dataclasses import dataclass
from pathlib import Path

from .families import FAMILIES, family

SCHEMA = "lumiai.model/v1"
REQUIRED = ("schema", "name", "family", "version", "base", "base_repo", "method", "artifacts", "dataset", "metrics",
            "created")
_NAME = re.compile(r"^(Lumi[A-Za-z]+)-v(\d+)$")


@dataclass
class ModelVersion:
    path: Path
    meta: dict

    @property
    def name(self) -> str:
        return self.meta["name"]

    @property
    def version(self) -> int:
        return int(self.meta["version"])

    @property
    def family(self) -> str:
        return self.meta["family"]

    def artifact(self, kind: str) -> Path | None:
        for a in self.meta.get("artifacts", []):
            if a.get("kind") == kind:
                p = self.path / a["path"]
                return p if p.exists() else None
        return None

    def to_dict(self) -> dict:
        return {**self.meta, "path": str(self.path)}


def validate(meta: dict) -> list[str]:
    errs = [f"missing {k}" for k in REQUIRED if k not in meta]
    if meta.get("schema") != SCHEMA:
        errs.append("bad schema")
    if meta.get("family") not in FAMILIES:
        errs.append(f"unknown family {meta.get('family')!r}")
    for a in meta.get("artifacts", []) or []:
        if "path" not in a or "kind" not in a:
            errs.append("artifact needs path + kind")
        elif ".." in Path(a["path"]).parts or Path(a["path"]).is_absolute():
            errs.append(f"unsafe artifact path {a['path']}")
    return errs


class Registry:
    def __init__(self, root: Path):
        self.root = Path(root)
        self.root.mkdir(parents=True, exist_ok=True)
        self._lock = threading.Lock()

    # ---------- listing
    def family_dir(self, fam: str) -> Path:
        return self.root / family(fam).name

    def versions(self, fam: str) -> list[ModelVersion]:
        d = self.family_dir(fam)
        out = []
        if d.exists():
            for p in d.iterdir():
                m = _NAME.match(p.name)
                mj = p / "model.json"
                if p.is_dir() and m and mj.exists():
                    try:
                        out.append(ModelVersion(p, json.loads(mj.read_text("utf-8"))))
                    except (json.JSONDecodeError, OSError):
                        continue
        return sorted(out, key=lambda v: v.version)

    def get(self, name: str) -> ModelVersion | None:
        m = _NAME.match(name or "")
        if not m:
            return None
        for v in self.versions(m.group(1)):
            if v.name == name:
                return v
        return None

    def next_version(self, fam: str) -> int:
        d = self.family_dir(fam)
        nums = [int(m.group(2)) for p in (d.iterdir() if d.exists() else []) if (m := _NAME.match(p.name.split(".")[0]))]
        return max(nums, default=0) + 1

    # ---------- active selection (data/lumi/models/active.json)
    def _active_file(self) -> Path:
        return self.root / "active.json"

    def _read_active(self) -> dict:
        f = self._active_file()
        try:
            return json.loads(f.read_text("utf-8")) if f.exists() else {}
        except (json.JSONDecodeError, OSError):
            return {}

    def set_active(self, fam: str, name: str | None) -> None:
        fam = family(fam).name
        if name and not (v := self.get(name)) or (name and v.family != fam):
            raise ValueError(f"no version {name!r} in {fam}")
        with self._lock:
            data = self._read_active()
            data[fam] = name or ""
            tmp = self._active_file().with_suffix(".tmp")
            tmp.write_text(json.dumps(data, indent=2), "utf-8")
            tmp.replace(self._active_file())

    def active(self, fam: str) -> ModelVersion | None:
        name = self._read_active().get(family(fam).name) or ""
        return self.get(name) if name else None

    # ---------- registering
    def register(self, fam: str, *, base: str, base_repo: str, method: str, files: dict[str, Path] | None = None,
                 dataset: dict | None = None, metrics: dict | None = None, training: dict | None = None,
                 compute: str = "local", base_license: str = "", non_commercial: bool = False, notes: str = "",
                 extra: dict | None = None, move: bool = True, activate: bool = True) -> ModelVersion:
        """files maps artifact kind -> file or folder (moved/copied into the version folder)."""
        f = family(fam)
        with self._lock:
            n = self.next_version(f.name)
            name = f"{f.name}-v{n}"
            final = self.family_dir(f.name) / name
            tmp = final.with_name(name + ".tmp")
            if tmp.exists():
                shutil.rmtree(tmp)
            tmp.mkdir(parents=True)
            artifacts = []
            for kind, src in (files or {}).items():
                src = Path(src)
                dest = tmp / src.name
                if move:
                    shutil.move(str(src), dest)
                elif src.is_dir():
                    shutil.copytree(src, dest)
                else:
                    shutil.copy2(src, dest)
                size = sum(p.stat().st_size for p in dest.rglob("*") if p.is_file()) if dest.is_dir() else dest.stat().st_size
                artifacts.append({"kind": kind, "path": dest.name, "bytes": size})
            meta = {"schema": SCHEMA, "name": name, "family": f.name, "version": n, "base": base, "base_repo": base_repo,
                    "base_license": base_license, "non_commercial": bool(non_commercial), "method": method,
                    "artifacts": artifacts, "dataset": dataset or {}, "metrics": metrics or {},
                    "training": training or {}, "compute": compute, "notes": notes,
                    "created": time.strftime("%Y-%m-%dT%H:%M:%S%z"), **(extra or {})}
            errs = validate(meta)
            if errs:
                shutil.rmtree(tmp, ignore_errors=True)
                raise ValueError("; ".join(errs))
            (tmp / "model.json").write_text(json.dumps(meta, indent=2, ensure_ascii=False), "utf-8")
            tmp.rename(final)
        v = ModelVersion(final, meta)
        if activate:
            self.set_active(f.name, name)
        return v

    def import_zip(self, zip_path: Path, activate: bool = True) -> ModelVersion:
        """Register a model exported by a cloud notebook (zip with model.json at the root + artifacts)."""
        work = self.root / ".import" / Path(zip_path).stem
        if work.exists():
            shutil.rmtree(work)
        work.mkdir(parents=True)
        try:
            with zipfile.ZipFile(zip_path) as z:
                for info in z.infolist():
                    target = (work / info.filename).resolve()
                    if work.resolve() not in target.parents and target != work.resolve():
                        raise ValueError(f"unsafe path in zip: {info.filename}")
                z.extractall(work)
            mj = next(iter(sorted(work.rglob("model.json"), key=lambda p: len(p.parts))), None)
            if mj is None:
                raise ValueError("zip has no model.json - export it with the LumiAI cloud notebook")
            meta = json.loads(mj.read_text("utf-8"))
            src_root = mj.parent
            errs = [e for e in validate(meta) if e not in ("missing version", "missing name")]
            if errs:
                raise ValueError("invalid model.json: " + "; ".join(errs))
            files = {}
            for a in meta["artifacts"]:
                p = src_root / a["path"]
                if not p.exists():
                    raise ValueError(f"artifact missing from zip: {a['path']}")
                files[a["kind"]] = p
            keep = {k: v for k, v in meta.items() if k not in ("schema", "name", "family", "version", "base", "base_repo",
                                                               "method", "artifacts", "dataset", "metrics", "training",
                                                               "compute", "base_license", "non_commercial", "notes",
                                                               "created")}
            keep["imported_from"] = {"zip": Path(zip_path).name, "cloud_name": meta.get("name"),
                                     "cloud_created": meta.get("created")}
            return self.register(meta["family"], base=meta["base"], base_repo=meta["base_repo"], method=meta["method"],
                                 files=files, dataset=meta.get("dataset"), metrics=meta.get("metrics"),
                                 training=meta.get("training"), compute=meta.get("compute") or "cloud",
                                 base_license=meta.get("base_license", ""),
                                 non_commercial=meta.get("non_commercial", False), notes=meta.get("notes", ""),
                                 extra=keep, activate=activate)
        finally:
            shutil.rmtree(work, ignore_errors=True)

    def delete(self, name: str) -> bool:
        v = self.get(name)
        if not v:
            return False
        act = self.active(v.family)
        if act and act.name == name:
            self.set_active(v.family, None)
        shutil.rmtree(v.path)
        return True
